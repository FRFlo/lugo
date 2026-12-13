package quality

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// constRandom always answers the same: loss is then all or nothing.
type constRandom float64

func (c constRandom) Float64() float64 { return float64(c) }

type seqRandom struct {
	mu     sync.Mutex
	values []float64
}

func (s *seqRandom) Float64() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.values[0]
	if len(s.values) > 1 {
		s.values = s.values[1:]
	}
	return v
}

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func TestShaperLossAndLatency(t *testing.T) {
	s := &shaper{rnd: &seqRandom{values: []float64{0.05, 0.5, 0.5}}, c: Conditions{LossPercent: 10, LatencyMs: 40, JitterMs: 20}}
	if p := s.plan(epoch, 100, true); p.reason != droppedLoss || len(p.dues) != 0 {
		t.Errorf("0.05 < 10%% must be lost: %+v", p)
	}
	p := s.plan(epoch, 100, true)
	// loss draw 0.5 keeps it, jitter draw 0.5 adds 10 ms.
	if p.reason != kept || len(p.dues) != 1 || p.dues[0] != epoch.Add(50*time.Millisecond) {
		t.Errorf("plan = %+v", p)
	}
	if stream := s.plan(epoch, 100, false); stream.reason != kept {
		t.Error("streams are never lost: TCP would retransmit")
	}
}

func TestShaperJitterKeepsOrderButReorderDoesNot(t *testing.T) {
	s := &shaper{rnd: &seqRandom{values: []float64{1, 0}}, c: Conditions{JitterMs: 100}}
	first := s.plan(epoch, 10, true).dues[0]
	second := s.plan(epoch.Add(time.Millisecond), 10, true).dues[0]
	if second.Before(first) {
		t.Errorf("jitter reordered packets: %v then %v", first, second)
	}
	r := &shaper{rnd: &seqRandom{values: []float64{0, 0, 0, 0.99}}, c: Conditions{ReorderPercent: 50}}
	held := r.plan(epoch, 10, true)
	next := r.plan(epoch.Add(time.Millisecond), 10, true)
	if !held.reordered || !held.dues[0].After(next.dues[0]) {
		t.Errorf("held = %+v next = %+v", held, next)
	}
}

func TestShaperDuplicate(t *testing.T) {
	s := &shaper{rnd: constRandom(0.5), c: Conditions{DuplicatePercent: 100, LatencyMs: 10}}
	p := s.plan(epoch, 10, true)
	if len(p.dues) != 2 || !p.dues[1].After(p.dues[0]) {
		t.Errorf("dues = %v", p.dues)
	}
	if got := s.plan(epoch, 10, false); len(got.dues) != 1 {
		t.Error("streams are not duplicated")
	}
}

func TestShaperBandwidth(t *testing.T) {
	// 1000 bytes at 80 kbit/s take 100 ms of link time.
	s := &shaper{rnd: constRandom(0), c: Conditions{BandwidthKbps: 80}}
	a := s.plan(epoch, 1000, true).dues[0]
	b := s.plan(epoch, 1000, true).dues[0]
	if a != epoch.Add(100*time.Millisecond) || b != epoch.Add(200*time.Millisecond) {
		t.Errorf("a = %v b = %v", a.Sub(epoch), b.Sub(epoch))
	}
	if s.backlog(epoch) != 200*time.Millisecond {
		t.Errorf("backlog = %v", s.backlog(epoch))
	}
	for range 30 {
		s.plan(epoch, 1000, true)
	}
	if p := s.plan(epoch, 1000, true); p.reason != droppedBacklog {
		t.Error("a datagram behind more than the maximum backlog is dropped")
	}
	if p := s.plan(epoch, 1000, false); p.reason != kept {
		t.Error("a stream waits instead of dropping")
	}
}

func TestConditionsValidation(t *testing.T) {
	for _, c := range []Conditions{{LatencyMs: -1}, {LatencyMs: 10001}, {LossPercent: 101}, {DuplicatePercent: -1}, {ReorderPercent: 200}, {BandwidthKbps: 7}, {BandwidthKbps: 2_000_000}, {JitterMs: -5}} {
		if c.validate() == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	if (Conditions{LatencyMs: 100, JitterMs: 10, LossPercent: 5, BandwidthKbps: 8}).validate() != nil || (Conditions{}).validate() != nil {
		t.Error("valid conditions refused")
	}
}

func TestDelayQueueOrderAndBound(t *testing.T) {
	q := newDelayQueue(3, 100, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go q.run(ctx)
	var mu sync.Mutex
	var order []int
	done := make(chan struct{})
	now := time.Now()
	push := func(n int, after time.Duration) bool {
		return q.push(now.Add(after), 10, func() {
			mu.Lock()
			order = append(order, n)
			if len(order) == 3 {
				close(done)
			}
			mu.Unlock()
		})
	}
	if !push(3, 60*time.Millisecond) || !push(1, 10*time.Millisecond) || !push(2, 30*time.Millisecond) {
		t.Fatal("push refused")
	}
	if push(4, time.Hour) {
		t.Error("the queue must refuse beyond its bound")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("callbacks did not run")
	}
	if order[0] != 1 || order[1] != 2 || order[2] != 3 {
		t.Errorf("order = %v", order)
	}
}

func udpEcho(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			conn.WriteToUDP(buf[:n], from)
		}
	}()
	return conn
}

func startRelay(t *testing.T, target string, up, down Conditions) *Relay {
	t.Helper()
	r, err := StartRelay(context.Background(), 0, target, up, down, constRandom(0.5), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

func dialRelay(t *testing.T, r *Relay) *net.UDPConn {
	t.Helper()
	addr, _ := net.ResolveUDPAddr("udp", r.Address())
	c, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func roundTrip(c *net.UDPConn, payload string, wait time.Duration) (string, time.Duration, bool) {
	start := time.Now()
	c.Write([]byte(payload))
	buf := make([]byte, 2048)
	c.SetReadDeadline(time.Now().Add(wait))
	n, err := c.Read(buf)
	return string(buf[:n]), time.Since(start), err == nil
}

func TestRelayUDPPassThroughAndLatency(t *testing.T) {
	echo := udpEcho(t)
	r := startRelay(t, echo.LocalAddr().String(), Conditions{}, Conditions{})
	c := dialRelay(t, r)
	if got, _, ok := roundTrip(c, "hello", time.Second); !ok || got != "hello" {
		t.Fatalf("echo = %q %v", got, ok)
	}
	r.SetConditions(Conditions{LatencyMs: 60}, Conditions{LatencyMs: 60})
	got, took, ok := roundTrip(c, "slow", 2*time.Second)
	if !ok || got != "slow" || took < 110*time.Millisecond {
		t.Errorf("echo = %q after %v (%v), want at least the two delays", got, took, ok)
	}
	st := r.Status()
	if st.UDPUp.Delivered != 2 || st.UDPDown.Delivered != 2 || st.UDPSessions != 1 || st.Up.LatencyMs != 60 {
		t.Errorf("status = %+v", st)
	}
}

func TestRelayUDPLossIsPerDirection(t *testing.T) {
	echo := udpEcho(t)
	r := startRelay(t, echo.LocalAddr().String(), Conditions{}, Conditions{LossPercent: 100})
	c := dialRelay(t, r)
	if _, _, ok := roundTrip(c, "lost on the way back", 300*time.Millisecond); ok {
		t.Fatal("the reply must be lost")
	}
	st := r.Status()
	if st.UDPUp.Delivered != 1 || st.UDPDown.Lost != 1 || st.UDPDown.Delivered != 0 {
		t.Errorf("status = %+v", st)
	}
}

func TestRelayCutDropsThenRecovers(t *testing.T) {
	echo := udpEcho(t)
	r := startRelay(t, echo.LocalAddr().String(), Conditions{}, Conditions{})
	c := dialRelay(t, r)
	r.Cut(300 * time.Millisecond)
	if st := r.Status(); st.CutSeconds <= 0 {
		t.Errorf("cut not reported: %+v", st)
	}
	if _, _, ok := roundTrip(c, "during", 100*time.Millisecond); ok {
		t.Fatal("traffic crossed a cut")
	}
	time.Sleep(300 * time.Millisecond)
	if got, _, ok := roundTrip(c, "after", time.Second); !ok || got != "after" {
		t.Errorf("no recovery: %q %v", got, ok)
	}
	if st := r.Status(); st.UDPUp.CutDropped != 1 || st.CutSeconds != 0 {
		t.Errorf("status = %+v", st)
	}
	r.Cut(time.Hour)
	r.Cut(0)
	if r.Status().CutSeconds != 0 {
		t.Error("a cut of zero ends the interruption")
	}
}

func TestRelayBoundsUDPSessions(t *testing.T) {
	echo := udpEcho(t)
	r := startRelay(t, echo.LocalAddr().String(), Conditions{}, Conditions{})
	for i := range maxUDPSessions + 1 {
		c := dialRelay(t, r)
		c.Write([]byte{byte(i)})
	}
	deadline := time.Now().Add(2 * time.Second)
	for r.Status().Refused == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if st := r.Status(); st.Refused != 1 || st.UDPSessions != maxUDPSessions {
		t.Errorf("status = %+v", st)
	}
}

func tcpEcho(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	return l
}

func TestRelayTCPSharesThePortAndShapesTheStream(t *testing.T) {
	echo := tcpEcho(t)
	r, err := StartRelay(context.Background(), 0, echo.Addr().String(), Conditions{LatencyMs: 50}, Conditions{LatencyMs: 50}, constRandom(0.5), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	tcp, err := net.Dial("tcp", r.Address())
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	udpAddr, _ := net.ResolveUDPAddr("udp", r.Address())
	if tcpAddr := r.tcp.Addr().(*net.TCPAddr); udpAddr.Port != tcpAddr.Port || !tcpAddr.IP.IsLoopback() {
		t.Errorf("tcp %v udp %v: ENet and the handshake share the port, on the loopback only", tcpAddr, udpAddr)
	}
	start := time.Now()
	tcp.Write([]byte("GET /info.json"))
	buf := make([]byte, 64)
	tcp.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := io.ReadFull(tcp, buf[:14])
	if err != nil || string(buf[:n]) != "GET /info.json" {
		t.Fatalf("echo = %q %v", buf[:n], err)
	}
	if took := time.Since(start); took < 95*time.Millisecond {
		t.Errorf("round trip %v, want both delays", took)
	}
	if st := r.Status(); st.TCPActive != 1 || st.TCPUp.Bytes != 14 || st.TCPDown.Bytes != 14 {
		t.Errorf("status = %+v", st)
	}
}

func TestRelayTCPBandwidthAndCut(t *testing.T) {
	echo := tcpEcho(t)
	// 4000 bytes at 320 kbit/s: 100 ms each way.
	r, err := StartRelay(context.Background(), 0, echo.Addr().String(), Conditions{BandwidthKbps: 320}, Conditions{}, constRandom(0.5), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	tcp, _ := net.Dial("tcp", r.Address())
	defer tcp.Close()
	start := time.Now()
	tcp.Write(make([]byte, 4000))
	io.ReadFull(tcp, make([]byte, 4000))
	if took := time.Since(start); took < 90*time.Millisecond {
		t.Errorf("4000 bytes arrived in %v despite the bandwidth limit", took)
	}
	r.SetConditions(Conditions{}, Conditions{})
	r.Cut(300 * time.Millisecond)
	start = time.Now()
	tcp.Write([]byte("x"))
	tcp.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(tcp, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 250*time.Millisecond {
		t.Errorf("a cut must stall the connection, answer came after %v", took)
	}
}

func TestRelayRefusesToForwardToItselfAndFreesItsPort(t *testing.T) {
	echo := tcpEcho(t)
	r := startRelay(t, echo.Addr().String(), Conditions{}, Conditions{})
	port := r.tcp.Addr().(*net.TCPAddr).Port
	if _, err := StartRelay(context.Background(), port, echo.Addr().String(), Conditions{}, Conditions{}, constRandom(0), time.Now); err == nil {
		t.Error("the port is taken: starting must fail")
	}
	if _, err := StartRelay(context.Background(), 0, "127.0.0.1:0", Conditions{}, Conditions{}, constRandom(0), time.Now); err != nil {
		t.Errorf("unexpected: %v", err)
	}
	r.Close()
	r.Close()
	again, err := StartRelay(context.Background(), port, echo.Addr().String(), Conditions{}, Conditions{}, constRandom(0), time.Now)
	if err != nil {
		t.Fatalf("port not released: %v", err)
	}
	again.Close()
}

func TestRelayClosesWithItsContext(t *testing.T) {
	echo := tcpEcho(t)
	ctx, cancel := context.WithCancel(context.Background())
	r, err := StartRelay(ctx, 0, echo.Addr().String(), Conditions{}, Conditions{}, constRandom(0), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	tcp, _ := net.Dial("tcp", r.Address())
	defer tcp.Close()
	cancel()
	tcp.SetReadDeadline(time.Now().Add(2 * time.Second))
	// The relay's goroutines end with the context; Close then returns at once.
	done := make(chan struct{})
	go func() { r.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close hangs")
	}
}
