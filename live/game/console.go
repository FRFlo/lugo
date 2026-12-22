package game

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/server/console"
)

const (
	idleFlush      = 250 * time.Millisecond
	maxCommandOut  = 200
	reconnectFirst = time.Second
	reconnectMax   = 15 * time.Second
)

type lineParser interface {
	Line(channel, text string) (live.Entry, bool)
	Flush() (live.Entry, bool)
}

// gameConsole is the DevCon console of one client: an optional background
// reader that feeds the timeline, and commands.
type gameConsole struct {
	client   string
	address  string
	timeline *live.Timeline

	pmu      sync.Mutex // parser, channels and commands
	parser   lineParser
	channels map[uint32]string
	commands map[string]bool

	mu         sync.Mutex
	session    *devconSession
	background bool
	retry      time.Duration // first reconnection delay
}

func newGameConsole(env *live.Env, client, address string) *gameConsole {
	return &gameConsole{
		client:   client,
		address:  address,
		timeline: env.Timeline,
		parser:   console.NewParser(env.Workspace.Resolve),
		channels: map[uint32]string{},
		commands: map[string]bool{},
		retry:    reconnectFirst,
	}
}

func (c *gameConsole) note(text string) {
	c.timeline.Append(live.Entry{Source: live.SourceClient, Kind: live.KindState, Client: c.client, Name: "console", Text: text})
}

func (c *gameConsole) record(e live.Entry) {
	e.Source, e.Client = live.SourceClient, c.client
	if e.Kind == "" {
		e.Kind = live.KindLog
	}
	c.timeline.Append(e)
}

func (c *gameConsole) handle(msg devconMessage) {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	switch msg.kind {
	case "CHAN":
		c.channels = msg.channels
	case "CVAR":
		if len(c.commands) < 20000 {
			c.commands[msg.command] = true
		}
	case "PRNT":
		if entry, ok := c.parser.Line(c.channels[msg.hash], msg.text); ok {
			c.record(entry)
		}
	}
}

func (c *gameConsole) flush() {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	for {
		entry, ok := c.parser.Flush()
		if !ok {
			return
		}
		c.record(entry)
	}
}

// pump consumes a session until it ends or ctx is done. Lines held back by the
// parser (a script error waits for its stack) are released when the console
// goes quiet. observe, when set, sees every message after it was handled.
func (c *gameConsole) pump(ctx context.Context, s *devconSession, observe func(devconMessage)) error {
	defer c.flush()
	msgs, failure := s.messages()
	idle := time.NewTimer(idleFlush)
	defer idle.Stop()
	for {
		select {
		case msg, ok := <-msgs:
			if !ok {
				return failure()
			}
			c.handle(msg)
			if observe != nil {
				observe(msg)
			}
			idle.Reset(idleFlush)
		case <-idle.C:
			c.flush()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// run keeps a reader connected until ctx ends. It stays silent while the game
// is not running and only records connection changes.
func (c *gameConsole) run(ctx context.Context) {
	c.mu.Lock()
	c.background = true
	c.mu.Unlock()
	backoff := c.retry
	for ctx.Err() == nil {
		if s, err := dialDevCon(ctx, c.address); err == nil {
			c.mu.Lock()
			c.session = s
			c.mu.Unlock()
			c.note("game console connected")
			backoff = c.retry
			c.pump(ctx, s, nil)
			c.mu.Lock()
			c.session = nil
			c.mu.Unlock()
			s.close()
			c.note("game console disconnected")
		}
		if !sleep(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, reconnectMax)
	}
}

func (c *gameConsole) reachable(ctx context.Context) bool {
	c.mu.Lock()
	connected := c.session != nil
	c.mu.Unlock()
	if connected {
		return true
	}
	dialer := net.Dialer{Timeout: 500 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "tcp", c.address)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (c *gameConsole) unavailable(err error) error {
	return live.Errorf(live.CodeUnavailable, "the game console at %s is not reachable (%v)", c.address, err).
		WithHint("Start the game and check that clients[].consoleAddress is the DevCon port of this client (29200 by default).")
}

// send writes one command and does not wait for its output.
func (c *gameConsole) send(ctx context.Context, command string) error {
	_, err := c.exchange(ctx, command, 0)
	return err
}

// execute sends a command and returns the entries the console printed within
// window.
func (c *gameConsole) execute(ctx context.Context, command string, window time.Duration) (out []live.Entry, known bool, err error) {
	cursor := c.timeline.Cursor()
	if known, err = c.exchange(ctx, command, window); err != nil {
		return nil, false, err
	}
	match := func(e live.Entry) bool {
		return e.Source == live.SourceClient && e.Client == c.client && e.Kind != live.KindState
	}
	out, _, _ = c.timeline.Since(cursor, match, maxCommandOut)
	return out, known, nil
}

// exchange reports whether the game's console knows the command, which it only
// can once the game has announced its commands.
func (c *gameConsole) exchange(ctx context.Context, command string, window time.Duration) (known bool, err error) {
	c.mu.Lock()
	session, background := c.session, c.background
	c.mu.Unlock()
	if background {
		if session == nil {
			return false, c.unavailable(net.ErrClosed)
		}
		if err := session.send(command); err != nil {
			return false, c.unavailable(err)
		}
		sleep(ctx, window)
	} else if err := c.oneShot(ctx, command, window); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	c.flush()
	c.pmu.Lock()
	defer c.pmu.Unlock()
	word, _, _ := strings.Cut(strings.TrimLeft(command, "+- "), " ")
	return len(c.commands) == 0 || c.commands[word], nil
}

// oneShot talks to a game that has no background reader. The command goes out
// once the game answered the handshake: the server treats each TCP chunk as one
// message, so two frames sent back to back could be merged and lost.
func (c *gameConsole) oneShot(ctx context.Context, command string, window time.Duration) error {
	s, err := dialDevCon(ctx, c.address)
	if err != nil {
		return c.unavailable(err)
	}
	defer s.close()
	pctx, cancel := context.WithTimeout(ctx, window+2*time.Second)
	defer cancel()
	var once sync.Once
	sent, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		c.pump(pctx, s, func(msg devconMessage) {
			if msg.kind == "AINF" {
				once.Do(func() {
					s.send(command)
					close(sent)
				})
			}
		})
	}()
	select {
	case <-sent:
		sleep(pctx, window)
	case <-pctx.Done():
		err = c.unavailable(errors.New("no answer to the handshake"))
	}
	cancel()
	<-done
	return err
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
