package game

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

type timing struct {
	poll         time.Duration
	hungGrace    time.Duration // how long a frozen window is tolerated
	startGrace   time.Duration // how long a started game may take to show a window
	connectRetry time.Duration // how long a connection attempt is given
}

var defaultTiming = timing{poll: 2 * time.Second, hungGrace: 15 * time.Second, startGrace: 60 * time.Second, connectRetry: 30 * time.Second}

const (
	defaultWait   = 120 * time.Second
	maxWait       = 600 * time.Second
	maxLaunches   = 3
	probeTimeout  = 3 * time.Second
	exitWait      = 10 * time.Second
	closeGraceMax = 120
)

// snapshot is what the operating system shows of the game.
type snapshot struct {
	Processes []process
	Window    *window
	Crashed   bool
	Dialog    *window
}

func (m *manager) snapshot() (snapshot, error) {
	procs, win, dialog, err := scanGame(m.p.sys)
	return snapshot{procs, win, dialog != nil, dialog}, err
}

// connection is what the companion says. known is false when it cannot be asked.
type connection struct {
	known, connected, spawned bool
}

// probe asks the player's state through the companion: it only answers while
// the client is in the session, which is the confirmation we need.
func (m *manager) probe(ctx context.Context, t *target, running bool) connection {
	if t.undeclared() {
		return connection{}
	}
	if !running {
		return connection{known: true}
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	var state map[string]any
	err := m.env.CallAs(ctx, "player.state", map[string]string{"client": t.cfg.Name}, &state)
	if err == nil {
		spawned, ok := state["spawned"].(bool)
		return connection{known: true, connected: true, spawned: spawned || !ok}
	}
	if e := live.AsError(err); e.Code == live.CodeNotConfigured || e.Code == live.CodeNotFound && strings.HasPrefix(e.Message, "unknown action") {
		return connection{}
	}
	return connection{known: true}
}

var addressPattern = regexp.MustCompile(`^(\[[0-9A-Fa-f:]+\]|[A-Za-z0-9.-]+)(:[0-9]{1,5})?$`)

// address picks the server to join. Only the configured server or this
// computer: an agent must not send the game to an arbitrary host.
func (m *manager) address(explicit string) (string, error) {
	configured := m.env.Config.Server.Address
	if explicit == "" {
		if configured == "" {
			return "", live.Errorf(live.CodeNotConfigured, "server.address is not configured: pass address")
		}
		return configured, nil
	}
	if !addressPattern.MatchString(explicit) {
		return "", live.Errorf(live.CodeInvalid, "address must look like host:port")
	}
	if !strings.EqualFold(explicit, configured) && !hostIsLoopback(explicit) {
		return "", live.Errorf(live.CodeNotAllowed, "the game may only connect to the configured server.address or to this computer")
	}
	return explicit, nil
}

func (m *manager) open(t *target, address string) error {
	url := ""
	if address != "" {
		url = "fivem://connect/" + address
	}
	if t.cfg.Game != "" {
		return m.p.sys.Open(t.cfg.Game, url)
	}
	return m.p.sys.Open(url, "")
}

// until polls cond until it holds, ctx ends, or timeout passes.
func (m *manager) until(ctx context.Context, timeout time.Duration, cond func() bool) bool {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		if cond() {
			return true
		}
		if !sleep(ctx, m.timing.poll) {
			return false
		}
	}
}

func seconds(value, fallback, limit int) (time.Duration, error) {
	if value == 0 {
		value = fallback
	}
	if value < 1 || value > limit {
		return 0, live.Errorf(live.CodeInvalid, "timeoutSec must be between 1 and %d", limit)
	}
	return time.Duration(value) * time.Second, nil
}

type processInfo struct {
	PID  uint32 `json:"pid"`
	Name string `json:"name"`
}

type windowInfo struct {
	Title      string `json:"title"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Foreground bool   `json:"foreground"`
	Hung       bool   `json:"hung"`
}

type consoleInfo struct {
	Address   string `json:"address"`
	Reachable bool   `json:"reachable"`
	Reading   bool   `json:"reading"`
}

type statusResult struct {
	Client      string        `json:"client"`
	Supported   bool          `json:"supported"`
	Running     bool          `json:"running"`
	Processes   []processInfo `json:"processes"`
	Window      *windowInfo   `json:"window,omitempty"`
	CrashDialog bool          `json:"crashDialog"`
	// Progress is what FiveM's loading screen last said, from its log.
	Progress   *progressInfo   `json:"progress,omitempty"`
	Console    consoleInfo     `json:"console"`
	Connection string          `json:"connection"` // connected, disconnected or unknown
	Spawned    *bool           `json:"spawned,omitempty"`
	Emergency  emergencyStatus `json:"emergencyStop"`
	Held       []string        `json:"heldKeys"`
}

func (m *manager) status(ctx context.Context, t *target) (statusResult, error) {
	res := statusResult{Client: t.cfg.Name, Supported: m.p.supported, Processes: []processInfo{}, Emergency: m.emergency.status(), Held: t.input.heldNames(), Connection: "unknown"}
	t.console.mu.Lock()
	res.Console = consoleInfo{Address: t.console.address, Reading: t.console.session != nil}
	t.console.mu.Unlock()
	res.Console.Reachable = t.console.reachable(ctx)
	if !m.p.supported {
		return res, nil
	}
	snap, err := m.snapshot()
	if err != nil {
		return res, err
	}
	for _, p := range snap.Processes {
		res.Processes = append(res.Processes, processInfo{p.PID, p.Name})
	}
	res.Running, res.CrashDialog = len(snap.Processes) > 0, snap.Crashed
	res.Progress = readProgress(m.p.logs, time.Now())
	if w := snap.Window; w != nil {
		info := windowInfo{Title: w.Title, Hung: w.Hung}
		if area, err := m.p.sys.Client(w.Handle); err == nil {
			info.Width, info.Height = area.W, area.H
		}
		fg, err := m.p.sys.Foreground()
		info.Foreground = err == nil && fg.Handle == w.Handle
		res.Window = &info
	}
	if c := m.probe(ctx, t, res.Running && res.Window != nil); c.known {
		res.Connection = map[bool]string{true: "connected", false: "disconnected"}[c.connected]
		if c.connected {
			res.Spawned = &c.spawned
		}
	}
	return res, nil
}

type launchResult struct {
	Launched bool   `json:"launched"`
	Running  bool   `json:"running"`
	Address  string `json:"address,omitempty"`
	Next     string `json:"next,omitempty"`
}

// launch starts the game, which connects to address on its own. It confirms the
// process and its window, not the connection.
func (m *manager) launch(ctx context.Context, t *target, address string, wait time.Duration) (launchResult, error) {
	if snap, err := m.snapshot(); err != nil {
		return launchResult{}, err
	} else if len(snap.Processes) > 0 && snap.Window != nil {
		res := launchResult{Running: true}
		if t.undeclared() {
			res.Next = "The game was already running: call game.connect to join the server. " + declareNext
		}
		return res, nil
	}
	if err := m.open(t, address); err != nil {
		return launchResult{}, live.Errorf(live.CodeFailed, "cannot start the game: %v", err)
	}
	m.note(t, "game.launch", "game started")
	var dialog *window
	var dialogSince time.Time
	started := false
	if !m.until(ctx, wait, func() bool {
		snap, err := m.snapshot()
		if dialog = snap.Dialog; dialog == nil {
			dialogSince = time.Time{}
		} else if dialogSince.IsZero() {
			dialogSince = time.Now()
		}
		// A dialog that goes away, like the one before a game build switch,
		// is part of the start.
		lasting := dialog != nil && time.Since(dialogSince) > m.timing.hungGrace
		started = err == nil && len(snap.Processes) > 0 && snap.Window != nil
		return started || err == nil && lasting
	}) {
		return launchResult{Launched: true, Address: address}, live.Errorf(live.CodeTimeout, "the game was started but no game window appeared within %s", wait)
	}
	if !started {
		return launchResult{Launched: true, Address: address}, refused(dialog)
	}
	res := launchResult{Launched: true, Running: true, Address: address}
	if t.undeclared() {
		res.Next = declareNext
	}
	return res, nil
}

// refused reports the dialog FiveM showed instead of its window. Its text is
// not readable from here, only its title and owner.
func refused(d *window) error {
	return live.Errorf(live.CodeFailed, "FiveM showed a dialog instead of starting: %q (%s)", d.Title, d.Exe).
		WithHint("Ask the user what the dialog says, then have it closed. \"This application should be launched directly from the shell or a web browser\" means FiveM refused how it was started: launch it once yourself from the Start menu, or start Lugo outside the agent host's job object.")
}

type connectResult struct {
	Connected bool `json:"connected"`
	Spawned   bool `json:"spawned"`
	// AlreadyConnected is true when nothing had to be done.
	AlreadyConnected bool   `json:"alreadyConnected,omitempty"`
	Address          string `json:"address"`
	// Method is console when the running game was told to connect, link when
	// a fivem://connect link was opened.
	Method string `json:"method,omitempty"`
	Next   string `json:"next,omitempty"`
}

// join makes the game connect to address. A running game is told through its
// console, as the F8 command connect does: a fivem://connect link reaches it
// too, but it ignores the link on some screens, such as the one after being
// disconnected by the server. The link remains for a game that is not running
// or whose console does not answer.
func (m *manager) join(ctx context.Context, t *target, address string, running bool) (string, error) {
	if running && address != "" {
		if err := t.console.send(ctx, "connect "+address); err == nil {
			return "console", nil
		}
	}
	if err := m.open(t, address); err != nil {
		return "", live.Errorf(live.CodeFailed, "cannot start the game: %v", err)
	}
	return "link", nil
}

// connect joins the server and waits until the companion sees the player.
func (m *manager) connect(ctx context.Context, t *target, address string, wait time.Duration) (connectResult, error) {
	res := connectResult{Address: address}
	snap, err := m.snapshot()
	if err != nil {
		return res, err
	}
	running := len(snap.Processes) > 0 && snap.Window != nil
	if t.undeclared() {
		if res.Method, err = m.join(ctx, t, address, running); err != nil {
			return res, err
		}
		m.note(t, "game.connect", "connecting to the server")
		res.Next = declareNext
		return res, nil
	}
	c := m.probe(ctx, t, running)
	if !c.known {
		return res, noCompanion()
	}
	if c.connected && c.spawned {
		res.Connected, res.Spawned, res.AlreadyConnected = true, true, true
		return res, nil
	}
	if res.Method, err = m.join(ctx, t, address, running); err != nil {
		return res, err
	}
	m.note(t, "game.connect", "connecting to the server")
	if !m.until(ctx, wait, func() bool {
		snap, err := m.snapshot()
		c = m.probe(ctx, t, err == nil && len(snap.Processes) > 0 && snap.Window != nil)
		return c.connected && c.spawned
	}) {
		return res, live.Errorf(live.CodeTimeout, "the player did not appear on the server within %s", wait).
			WithHint("Call game.status, then game.logs for the reason, or game.ensure_ready to recover.")
	}
	res.Connected, res.Spawned = true, true
	m.note(t, "game.connect", "connected and spawned")
	return res, nil
}

func noCompanion() error {
	return live.Errorf(live.CodeNotConfigured, "the connection can only be confirmed through the companion, which is not available").
		WithHint("Install lugo_companion and set companion.token.")
}

type disconnectResult struct {
	Disconnected bool `json:"disconnected"`
}

func (m *manager) disconnect(ctx context.Context, t *target) (disconnectResult, error) {
	if err := t.console.send(ctx, "disconnect"); err != nil {
		return disconnectResult{}, err
	}
	if !m.until(ctx, 15*time.Second, func() bool {
		c := m.probe(ctx, t, true)
		return c.known && !c.connected
	}) {
		if !m.probe(ctx, t, true).known {
			return disconnectResult{}, noCompanion()
		}
		return disconnectResult{}, live.Errorf(live.CodeTimeout, "the game is still connected 15 seconds after the disconnect command")
	}
	m.note(t, "game.disconnect", "disconnected")
	return disconnectResult{Disconnected: true}, nil
}

type closeResult struct {
	Closed     bool     `json:"closed"`
	Method     string   `json:"method"` // not_running, quit or terminated
	Terminated []string `json:"terminated,omitempty"`
}

// close asks the game to quit, then terminates FiveM processes that remain.
func (m *manager) close(ctx context.Context, t *target, grace time.Duration) (closeResult, error) {
	snap, err := m.snapshot()
	if err != nil {
		return closeResult{}, err
	}
	if len(snap.Processes) == 0 {
		return closeResult{Closed: true, Method: "not_running"}, nil
	}
	if t.console.send(ctx, "quit") == nil && m.until(ctx, grace, m.exited) {
		m.note(t, "game.close", "game quit")
		return closeResult{Closed: true, Method: "quit"}, nil
	}
	if err := ctx.Err(); err != nil {
		return closeResult{}, err
	}
	return m.terminate(ctx, t)
}

func (m *manager) exited() bool {
	snap, err := m.snapshot()
	return err == nil && len(snap.Processes) == 0
}

// terminate kills the FiveM processes, and only those: findGame only returns
// FiveM executables.
func (m *manager) terminate(ctx context.Context, t *target) (closeResult, error) {
	res := closeResult{Method: "terminated"}
	snap, err := m.snapshot()
	if err != nil {
		return res, err
	}
	for _, p := range snap.Processes {
		if err := m.p.sys.Terminate(p.PID); err == nil {
			res.Terminated = append(res.Terminated, p.Name)
		}
	}
	if !m.until(ctx, exitWait, m.exited) {
		return res, live.Errorf(live.CodeFailed, "FiveM processes are still running after they were terminated")
	}
	res.Closed = true
	m.note(t, "game.close", "game terminated")
	return res, nil
}

type step int

const (
	stepReady step = iota
	stepWait
	stepLaunch
	stepRestart
	stepConnect
)

type ensureState struct {
	launches                         int
	lastOpen, hungSince, windowSince time.Time
	dialogSince                      time.Time
}

// decide is the recovery policy of ensure_ready: what to do now, and why.
func (m *manager) decide(s snapshot, c connection, st *ensureState, now time.Time) (step, string) {
	switch {
	case s.Crashed:
		// FiveM also shows passing dialogs, such as the countdown before it
		// restarts on another game build: only one that stays is a crash.
		if st.dialogSince.IsZero() {
			st.dialogSince = now
		}
		if now.Sub(st.dialogSince) > m.timing.hungGrace {
			return stepRestart, "a crash dialog is showing"
		}
		return stepWait, "a FiveM dialog is showing"
	}
	st.dialogSince = time.Time{}
	switch {
	case len(s.Processes) == 0 && !st.lastOpen.IsZero() && now.Sub(st.lastOpen) < m.timing.startGrace:
		return stepWait, "waiting for the game to start"
	case len(s.Processes) == 0:
		return stepLaunch, "the game is not running"
	}
	if s.Window == nil {
		if st.windowSince.IsZero() {
			st.windowSince = now
		}
		if now.Sub(st.windowSince) > m.timing.startGrace {
			return stepRestart, "the game never showed its window"
		}
		return stepWait, "waiting for the game window"
	}
	st.windowSince = time.Time{}
	if s.Window.Hung {
		if st.hungSince.IsZero() {
			st.hungSince = now
		}
		if now.Sub(st.hungSince) > m.timing.hungGrace {
			return stepRestart, "the game does not respond"
		}
		return stepWait, "the game window is not responding yet"
	}
	st.hungSince = time.Time{}
	switch {
	case c.connected && c.spawned:
		return stepReady, "connected and spawned"
	case c.connected:
		return stepWait, "connected, waiting for the player to spawn"
	case st.lastOpen.IsZero() || now.Sub(st.lastOpen) >= m.timing.connectRetry:
		return stepConnect, "the game is not connected"
	}
	return stepWait, "waiting for the connection"
}

type ensureResult struct {
	Ready bool     `json:"ready"`
	Steps []string `json:"steps"`
}

// ensureReady brings the game to "connected and spawned", whatever state it is
// in, and says what it had to do.
func (m *manager) ensureReady(ctx context.Context, t *target, address string, wait time.Duration) (ensureResult, error) {
	res := ensureResult{Steps: []string{}}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var st ensureState
	var last string
	for {
		snap, err := m.snapshot()
		if err != nil {
			return res, err
		}
		c := m.probe(ctx, t, len(snap.Processes) > 0 && snap.Window != nil)
		if !c.known {
			return res, noCompanion()
		}
		next, why := m.decide(snap, c, &st, time.Now())
		if next == stepReady {
			res.Ready = true
			return res, nil
		}
		if next != stepWait {
			if (next == stepLaunch || next == stepRestart) && st.launches >= maxLaunches {
				return res, live.Errorf(live.CodeFailed, "the game was restarted %d times and is still not ready (%s)", maxLaunches, why)
			}
			res.Steps = append(res.Steps, map[step]string{stepLaunch: "launch", stepRestart: "restart", stepConnect: "connect"}[next]+": "+why)
			if err := m.recover(ctx, t, next, address, &st); err != nil {
				return res, err
			}
		}
		last = why
		if !sleep(ctx, m.timing.poll) {
			if ctx.Err() == context.DeadlineExceeded {
				return res, live.Errorf(live.CodeTimeout, "the game is not ready after %s: %s", wait, last)
			}
			return res, ctx.Err()
		}
	}
}

func (m *manager) recover(ctx context.Context, t *target, next step, address string, st *ensureState) error {
	if next == stepRestart {
		res, err := m.terminate(ctx, t)
		if err != nil {
			return err
		}
		m.note(t, "game.ensure_ready", "game restarted: "+res.Method)
	}
	if next == stepLaunch || next == stepRestart {
		st.launches++
	}
	st.lastOpen = time.Now()
	_, err := m.join(ctx, t, address, next == stepConnect)
	return err
}
