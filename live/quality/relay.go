package quality

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FRFlo/lugo/live"
)

// Bounds of the relay. It is a test tool on the loopback, not a proxy.
const (
	maxUDPSessions = 16
	maxTCPConns    = 64
	queuePackets   = 4096
	queueBytes     = 8 << 20
	udpIdle        = 60 * time.Second
	streamChunk    = 16 << 10
	streamQueue    = 32
	dialTimeout    = 5 * time.Second
	maxDatagram    = 65535
)

// counters tally one kind of traffic of one direction.
type counters struct {
	received, delivered, lost, queueFull, cutDropped, duplicated, reordered, bytes atomic.Uint64
}

// DirectionStats counts what happened to the traffic of one direction.
type DirectionStats struct {
	Received   uint64 `json:"received"`
	Delivered  uint64 `json:"delivered"`
	Lost       uint64 `json:"lost"`
	QueueFull  uint64 `json:"droppedQueueFull"`
	CutDropped uint64 `json:"droppedWhileCut"`
	Duplicated uint64 `json:"duplicated"`
	Reordered  uint64 `json:"reordered"`
	Bytes      uint64 `json:"bytes"`
}

func (c *counters) snapshot() DirectionStats {
	return DirectionStats{c.received.Load(), c.delivered.Load(), c.lost.Load(), c.queueFull.Load(), c.cutDropped.Load(), c.duplicated.Load(), c.reordered.Load(), c.bytes.Load()}
}

// direction is one way through the relay: up goes from the game to the server,
// down comes back.
type direction struct {
	shaper *shaper
	queue  *delayQueue
	udp    counters
	tcp    counters
}

// RelayStatus is a snapshot for network.status.
type RelayStatus struct {
	Address     string         `json:"address"`
	Target      string         `json:"target"`
	Up          Conditions     `json:"up"`
	Down        Conditions     `json:"down"`
	CutSeconds  float64        `json:"cutRemainingSeconds"`
	UDPSessions int            `json:"udpSessions"`
	TCPActive   int            `json:"tcpConnections"`
	TCPTotal    uint64         `json:"tcpAccepted"`
	Refused     uint64         `json:"refusedSessions"`
	UDPUp       DirectionStats `json:"udpUp"`
	UDPDown     DirectionStats `json:"udpDown"`
	TCPUp       DirectionStats `json:"tcpUp"`
	TCPDown     DirectionStats `json:"tcpDown"`
	Uptime      float64        `json:"uptimeSeconds"`
}

type udpSession struct {
	client   *net.UDPAddr
	upstream *net.UDPConn
	lastSeen atomic.Int64
}

// Relay forwards UDP and TCP between a loopback port and one fixed server.
type Relay struct {
	target    string
	udpTarget *net.UDPAddr
	udp       *net.UDPConn
	tcp       net.Listener
	up, down  *direction
	now       func() time.Time
	started   time.Time
	cutUntil  atomic.Int64
	cancel    context.CancelFunc
	wg        sync.WaitGroup

	mu       sync.Mutex
	sessions map[string]*udpSession
	closed   bool
	tcpConns map[net.Conn]struct{}
	tcpTotal atomic.Uint64
	refused  atomic.Uint64
}

// StartRelay listens on 127.0.0.1:port (any free port when 0) for UDP and TCP.
// target is the only place traffic is ever sent.
func StartRelay(ctx context.Context, port int, target string, up, down Conditions, rnd Random, now func() time.Time) (*Relay, error) {
	udpTarget, err := net.ResolveUDPAddr("udp", target)
	if err != nil {
		return nil, live.Errorf(live.CodeNotConfigured, "server.address %q cannot be resolved: %v", target, err)
	}
	tcp, udp, err := listenBoth(port)
	if err != nil {
		return nil, err
	}
	listen := tcp.Addr().(*net.TCPAddr)
	if listen.Port == udpTarget.Port && udpTarget.IP.IsLoopback() {
		tcp.Close()
		udp.Close()
		return nil, live.Errorf(live.CodeInvalid, "the relay would forward to itself: the server listens on the same loopback port").WithHint("Pick another port.")
	}
	ctx, cancel := context.WithCancel(ctx)
	newDirection := func(c Conditions) *direction {
		s := &shaper{rnd: rnd}
		s.set(c)
		return &direction{shaper: s, queue: newDelayQueue(queuePackets, queueBytes, now)}
	}
	r := &Relay{
		target: target, udpTarget: udpTarget, udp: udp, tcp: tcp, now: now, started: now(), cancel: cancel,
		up: newDirection(up), down: newDirection(down),
		sessions: map[string]*udpSession{}, tcpConns: map[net.Conn]struct{}{},
	}
	for _, f := range []func(context.Context){r.up.queue.run, r.down.queue.run, r.readClients, r.acceptTCP, r.janitor} {
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			f(ctx)
		}()
	}
	return r, nil
}

// listenBoth binds the same port for TCP and UDP: the HTTP handshake and ENet
// share the number the game connects to.
func listenBoth(port int) (net.Listener, *net.UDPConn, error) {
	attempts := 1
	if port == 0 {
		attempts = 10
	}
	var last error
	for range attempts {
		tcp, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			last = err
			continue
		}
		udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: tcp.Addr().(*net.TCPAddr).Port})
		if err == nil {
			return tcp, udp, nil
		}
		tcp.Close()
		last = err
	}
	return nil, nil, live.Errorf(live.CodeUnavailable, "cannot listen on 127.0.0.1:%d: %v", port, last)
}

// Address is what the game must connect to.
func (r *Relay) Address() string { return r.tcp.Addr().String() }

// SetConditions changes the link without touching established sessions.
func (r *Relay) SetConditions(up, down Conditions) {
	r.up.shaper.set(up)
	r.down.shaper.set(down)
}

// Cut interrupts all traffic for d; zero ends an interruption.
func (r *Relay) Cut(d time.Duration) {
	if d <= 0 {
		r.cutUntil.Store(0)
		return
	}
	r.cutUntil.Store(r.now().Add(d).UnixNano())
}

func (r *Relay) cutRemaining() time.Duration {
	return max(time.Duration(r.cutUntil.Load()-r.now().UnixNano()), 0)
}

// Status returns a snapshot.
func (r *Relay) Status() RelayStatus {
	r.mu.Lock()
	sessions, active := len(r.sessions), len(r.tcpConns)/2
	r.mu.Unlock()
	return RelayStatus{
		Address: r.Address(), Target: r.target, Up: r.up.shaper.conditions(), Down: r.down.shaper.conditions(),
		CutSeconds: r.cutRemaining().Seconds(), UDPSessions: sessions, TCPActive: active, TCPTotal: r.tcpTotal.Load(), Refused: r.refused.Load(),
		UDPUp: r.up.udp.snapshot(), UDPDown: r.down.udp.snapshot(), TCPUp: r.up.tcp.snapshot(), TCPDown: r.down.tcp.snapshot(),
		Uptime: r.now().Sub(r.started).Seconds(),
	}
}

// Close stops listening and drops every session.
func (r *Relay) Close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	for _, s := range r.sessions {
		s.upstream.Close()
	}
	for c := range r.tcpConns {
		c.Close()
	}
	r.mu.Unlock()
	r.cancel()
	r.tcp.Close()
	r.udp.Close()
	r.wg.Wait()
}

func (r *Relay) readClients(ctx context.Context) {
	buf := make([]byte, maxDatagram)
	for {
		n, from, err := r.udp.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		session := r.session(ctx, from)
		if session == nil {
			continue
		}
		session.lastSeen.Store(r.now().UnixNano())
		packet := append([]byte(nil), buf[:n]...)
		r.forward(r.up, &r.up.udp, packet, true, func(data []byte) { _, _ = session.upstream.Write(data) })
	}
}

// forward applies the conditions of one direction to a datagram or a stream
// chunk and schedules its delivery.
func (r *Relay) forward(d *direction, stats *counters, data []byte, datagram bool, deliver func([]byte)) {
	stats.received.Add(1)
	if datagram && r.cutRemaining() > 0 {
		stats.cutDropped.Add(1)
		return
	}
	p := d.shaper.plan(r.now(), len(data), datagram)
	switch p.reason {
	case droppedLoss:
		stats.lost.Add(1)
		return
	case droppedBacklog:
		stats.queueFull.Add(1)
		return
	}
	if p.reordered {
		stats.reordered.Add(1)
	}
	for i, due := range p.dues {
		if !d.queue.push(due, len(data), func() {
			// Counted first: whoever sees the packet must also see the counter.
			stats.delivered.Add(1)
			stats.bytes.Add(uint64(len(data)))
			deliver(data)
		}) {
			stats.queueFull.Add(1)
		} else if i > 0 {
			stats.duplicated.Add(1)
		}
	}
}

func (r *Relay) session(ctx context.Context, client *net.UDPAddr) *udpSession {
	key := client.String()
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.sessions[key]; s != nil {
		return s
	}
	if r.closed || len(r.sessions) >= maxUDPSessions {
		r.refused.Add(1)
		return nil
	}
	upstream, err := net.DialUDP("udp", nil, r.udpTarget)
	if err != nil {
		return nil
	}
	s := &udpSession{client: client, upstream: upstream}
	s.lastSeen.Store(r.now().UnixNano())
	r.sessions[key] = s
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.readServer(ctx, key, s)
	}()
	return s
}

func (r *Relay) readServer(ctx context.Context, key string, s *udpSession) {
	defer func() {
		s.upstream.Close()
		r.mu.Lock()
		delete(r.sessions, key)
		r.mu.Unlock()
	}()
	buf := make([]byte, maxDatagram)
	for {
		n, err := s.upstream.Read(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			// ICMP refusals surface as read errors on a connected socket: the
			// server is down for now, the session stays for when it returns.
			select {
			case <-time.After(100 * time.Millisecond):
				continue
			case <-ctx.Done():
				return
			}
		}
		s.lastSeen.Store(r.now().UnixNano())
		packet := append([]byte(nil), buf[:n]...)
		r.forward(r.down, &r.down.udp, packet, true, func(data []byte) { _, _ = r.udp.WriteToUDP(data, s.client) })
	}
}

// janitor forgets sessions of games that went away.
func (r *Relay) janitor(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		r.mu.Lock()
		for _, s := range r.sessions {
			if r.now().UnixNano()-s.lastSeen.Load() > int64(udpIdle) {
				s.upstream.Close()
			}
		}
		r.mu.Unlock()
	}
}

func (r *Relay) acceptTCP(ctx context.Context) {
	for {
		client, err := r.tcp.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		r.mu.Lock()
		full := len(r.tcpConns)/2 >= maxTCPConns || r.closed
		r.mu.Unlock()
		if full {
			r.refused.Add(1)
			client.Close()
			continue
		}
		r.tcpTotal.Add(1)
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.serveTCP(ctx, client)
		}()
	}
}

func (r *Relay) serveTCP(ctx context.Context, client net.Conn) {
	dialer := net.Dialer{Timeout: dialTimeout}
	server, err := dialer.DialContext(ctx, "tcp", r.target)
	if err != nil {
		client.Close()
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		client.Close()
		server.Close()
		return
	}
	r.tcpConns[client], r.tcpConns[server] = struct{}{}, struct{}{}
	r.mu.Unlock()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); r.pump(ctx, client, server, r.up, &r.up.tcp) }()
	go func() { defer wg.Done(); r.pump(ctx, server, client, r.down, &r.down.tcp) }()
	wg.Wait()
	client.Close()
	server.Close()
	r.mu.Lock()
	delete(r.tcpConns, client)
	delete(r.tcpConns, server)
	r.mu.Unlock()
}

type paced struct {
	due  time.Time
	data []byte
}

// pump copies one direction of a TCP connection, delaying and pacing chunks in
// order. A cut stalls the stream instead of closing it: that is what a dead
// link looks like to the game.
func (r *Relay) pump(ctx context.Context, src, dst net.Conn, d *direction, stats *counters) {
	chunks := make(chan paced, streamQueue)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for c := range chunks {
			if !r.sleepUntil(ctx, c.due) || !r.waitCut(ctx) {
				src.Close()
				dst.Close()
				for range chunks {
				}
				return
			}
			stats.delivered.Add(1)
			stats.bytes.Add(uint64(len(c.data)))
			if _, err := dst.Write(c.data); err != nil {
				src.Close()
				for range chunks {
				}
				return
			}
		}
	}()
	buf := make([]byte, streamChunk)
	var readErr error
	for {
		var n int
		n, readErr = src.Read(buf)
		if n > 0 {
			stats.received.Add(1)
			// Backpressure instead of an unbounded queue: stop reading while the
			// bandwidth limit is booked far ahead.
			if wait := d.shaper.backlog(r.now()) - 250*time.Millisecond; wait > 0 && !r.sleepFor(ctx, wait) {
				break
			}
			p := d.shaper.plan(r.now(), n, false)
			chunks <- paced{due: p.dues[0], data: append([]byte(nil), buf[:n]...)}
		}
		if readErr != nil {
			break
		}
	}
	close(chunks)
	<-finished
	if closer, ok := dst.(interface{ CloseWrite() error }); ok && errors.Is(readErr, io.EOF) {
		_ = closer.CloseWrite()
		return
	}
	dst.Close()
	src.Close()
}

func (r *Relay) sleepFor(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (r *Relay) sleepUntil(ctx context.Context, due time.Time) bool {
	if wait := due.Sub(r.now()); wait > 0 {
		return r.sleepFor(ctx, wait)
	}
	return ctx.Err() == nil
}

func (r *Relay) waitCut(ctx context.Context) bool {
	for {
		remaining := r.cutRemaining()
		if remaining <= 0 {
			return ctx.Err() == nil
		}
		if !r.sleepFor(ctx, min(remaining, 100*time.Millisecond)) {
			return false
		}
	}
}
