package game

import (
	"context"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/FRFlo/lugo/live"
)

const (
	focusAttempts = 10
	focusPoll     = 100 * time.Millisecond
	tapHold       = 50 * time.Millisecond
	maxHold       = 30 * time.Second
	watchTick     = 250 * time.Millisecond
)

type heldKey struct {
	key key
	win uintptr
	at  time.Time
}

// input injects events into the game window and never anywhere else. The game
// window must be the foreground window before every single event; when it is
// not, the action aborts and everything held is released. Releases are sent
// without that check: they can only free a stuck key.
type input struct {
	sys system
	in  injector
	// ctx ends with the MCP server.
	ctx      context.Context
	tick     time.Duration
	maxHold  time.Duration
	mu       sync.Mutex // one input action at a time
	hmu      sync.Mutex // held and watching
	held     []heldKey
	watching bool
}

func newInput(ctx context.Context, p platform) *input {
	return &input{sys: p.sys, in: p.in, ctx: ctx, tick: watchTick, maxHold: maxHold}
}

// acquire finds the game window and brings it to the foreground.
func (i *input) acquire(ctx context.Context) (window, error) {
	_, win, _, err := findGame(i.sys)
	if err != nil {
		return window{}, err
	}
	if win == nil {
		return window{}, live.Errorf(live.CodeUnavailable, "the game window was not found").WithHint("Call game.status, then game.ensure_ready.")
	}
	for attempt := 0; attempt < focusAttempts; attempt++ {
		if fg, err := i.sys.Foreground(); err == nil && fg.Handle == win.Handle && isGameWindow(fg) {
			return *win, nil
		}
		if err := i.sys.Focus(win.Handle); err != nil {
			return window{}, live.Errorf(live.CodeUnavailable, "cannot bring the game to the foreground: %v", err)
		}
		if !sleep(ctx, focusPoll) {
			return window{}, ctx.Err()
		}
	}
	return window{}, live.Errorf(live.CodeUnavailable, "Windows refused to bring the game to the foreground").
		WithHint("Click once on the game window, then retry.")
}

func (i *input) focused(win uintptr) bool {
	fg, err := i.sys.Foreground()
	return err == nil && fg.Handle == win && isGameWindow(fg)
}

func (i *input) emit(ctx context.Context, win window, ev inputEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !i.focused(win.Handle) {
		return live.Errorf(live.CodeUnavailable, "the game window lost the focus: input aborted and keys released").
			WithHint("Do not use the computer while the agent controls the game, then retry.")
	}
	return i.in.Inject(ev)
}

func (i *input) isHeld(name string) bool {
	i.hmu.Lock()
	defer i.hmu.Unlock()
	for _, h := range i.held {
		if h.key.name == name {
			return true
		}
	}
	return false
}

func (i *input) heldNames() []string {
	i.hmu.Lock()
	defer i.hmu.Unlock()
	names := []string{}
	for _, h := range i.held {
		names = append(names, h.key.name)
	}
	return names
}

func (i *input) down(ctx context.Context, win window, k key) error {
	if i.isHeld(k.name) {
		return nil
	}
	down := map[string]bool{}
	for _, name := range i.heldNames() {
		down[name] = true
	}
	if err := checkCombo(down, k); err != nil {
		return err
	}
	// Recorded before sending: a failed send may still have pressed the key.
	i.hmu.Lock()
	i.held = append(i.held, heldKey{k, win.Handle, time.Now()})
	if !i.watching {
		i.watching = true
		go i.watch()
	}
	i.hmu.Unlock()
	return i.emit(ctx, win, k.event(false))
}

func (i *input) up(ctx context.Context, win window, k key) error {
	if !i.isHeld(k.name) {
		return nil
	}
	if err := i.emit(ctx, win, k.event(true)); err != nil {
		return err
	}
	i.hmu.Lock()
	defer i.hmu.Unlock()
	for n, h := range i.held {
		if h.key.name == k.name {
			i.held = append(i.held[:n], i.held[n+1:]...)
			break
		}
	}
	return nil
}

// releaseAll frees everything held, last pressed first.
func (i *input) releaseAll() {
	i.hmu.Lock()
	held := i.held
	i.held = nil
	i.hmu.Unlock()
	for n := len(held) - 1; n >= 0; n-- {
		i.in.Inject(held[n].key.event(true))
	}
}

// watch frees held keys when the game loses the focus or exits, when a key was
// held for too long, and when the server shuts down.
func (i *input) watch() {
	ticker := time.NewTicker(i.tick)
	defer ticker.Stop()
	for {
		select {
		case <-i.ctx.Done():
			i.releaseAll()
		case <-ticker.C:
		}
		i.hmu.Lock()
		if len(i.held) == 0 {
			i.watching = false
			i.hmu.Unlock()
			return
		}
		stale := false
		for _, h := range i.held {
			stale = stale || time.Since(h.at) > i.maxHold || !i.focused(h.win)
		}
		i.hmu.Unlock()
		if stale {
			i.releaseAll()
		}
	}
}

type keyStep struct {
	Keys       string `json:"keys"`
	Mode       string `json:"mode,omitempty"`
	DurationMs int    `json:"durationMs,omitempty"`
	AfterMs    int    `json:"afterMs,omitempty"`
}

type plannedStep struct {
	keys  []key
	mode  string
	hold  time.Duration
	after time.Duration
}

const (
	maxSteps    = 64
	maxStepHold = 10 * time.Second
	maxStepWait = 5 * time.Second
	maxPlan     = 60 * time.Second
)

// planKeys validates a whole sequence before any key is sent.
func planKeys(steps []keyStep) ([]plannedStep, error) {
	if len(steps) == 0 || len(steps) > maxSteps {
		return nil, live.Errorf(live.CodeInvalid, "give between 1 and %d steps", maxSteps)
	}
	var total time.Duration
	plan := make([]plannedStep, len(steps))
	for n, s := range steps {
		keys, err := parseCombo(s.Keys)
		if err != nil {
			return nil, err
		}
		p := plannedStep{keys: keys, mode: s.Mode, hold: time.Duration(s.DurationMs) * time.Millisecond, after: time.Duration(s.AfterMs) * time.Millisecond}
		switch p.mode {
		case "":
			p.mode = "press"
		case "press", "down", "up":
		default:
			return nil, live.Errorf(live.CodeInvalid, "step %d: mode must be press, down or up", n+1)
		}
		if p.hold < 0 || p.hold > maxStepHold || p.after < 0 || p.after > maxStepWait || p.hold > 0 && p.mode != "press" {
			return nil, live.Errorf(live.CodeInvalid, "step %d: durationMs is 0 to %d and only for press, afterMs is 0 to %d", n+1, maxStepHold.Milliseconds(), maxStepWait.Milliseconds())
		}
		if p.mode == "press" && p.hold == 0 {
			p.hold = tapHold
		}
		if total += p.hold + p.after; total > maxPlan {
			return nil, live.Errorf(live.CodeInvalid, "the sequence lasts more than %s", maxPlan)
		}
		plan[n] = p
	}
	return plan, nil
}

func (i *input) play(ctx context.Context, plan []plannedStep) (err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	win, err := i.acquire(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			i.releaseAll()
		}
	}()
	for _, s := range plan {
		switch s.mode {
		case "press", "down":
			for _, k := range s.keys {
				if err := i.down(ctx, win, k); err != nil {
					return err
				}
			}
		}
		if s.mode == "press" && !sleep(ctx, s.hold) {
			return ctx.Err()
		}
		if s.mode != "down" {
			for n := len(s.keys) - 1; n >= 0; n-- {
				if err := i.up(ctx, win, s.keys[n]); err != nil {
					return err
				}
			}
		}
		if !sleep(ctx, s.after) {
			return ctx.Err()
		}
	}
	return nil
}

const (
	maxTypeRunes = 256
	maxTypeDelay = 200 * time.Millisecond
)

func (i *input) typeText(ctx context.Context, text string, delay time.Duration) error {
	runes := []rune(text)
	if len(runes) == 0 || len(runes) > maxTypeRunes || delay < 0 || delay > maxTypeDelay {
		return live.Errorf(live.CodeInvalid, "text holds 1 to %d characters and delayMs is 0 to %d", maxTypeRunes, maxTypeDelay.Milliseconds())
	}
	for _, r := range runes {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 {
			return live.Errorf(live.CodeInvalid, "text must not hold control characters; use game.key for ENTER, TAB or BACKSPACE")
		}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	win, err := i.acquire(ctx)
	if err != nil {
		return err
	}
	for _, unit := range utf16.Encode(runes) {
		for _, up := range []bool{false, true} {
			if err := i.emit(ctx, win, inputEvent{Kind: evChar, Char: unit, Up: up}); err != nil {
				return err
			}
		}
		if !sleep(ctx, delay) {
			return ctx.Err()
		}
	}
	return nil
}

type point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type mouseArgs struct {
	Action     string `json:"action"`
	X          *int   `json:"x,omitempty"`
	Y          *int   `json:"y,omitempty"`
	DX         int    `json:"dx,omitempty"`
	DY         int    `json:"dy,omitempty"`
	Button     string `json:"button,omitempty"`
	Clicks     int    `json:"clicks,omitempty"`
	Delta      int    `json:"delta,omitempty"`
	ToX        *int   `json:"toX,omitempty"`
	ToY        *int   `json:"toY,omitempty"`
	DurationMs int    `json:"durationMs,omitempty"`
}

var mouseButtons = map[string]int{"": 1, "left": 1, "right": 2, "middle": 3, "x1": 4, "x2": 5}

const (
	maxMoveDelta = 5000
	maxWheel     = 20
	dragSteps    = 20
	maxDrag      = 5 * time.Second
)

func (a mouseArgs) validate() (button key, err error) {
	n, ok := mouseButtons[a.Button]
	if !ok {
		return key{}, live.Errorf(live.CodeInvalid, "button must be left, right, middle, x1 or x2")
	}
	button = keyTable["MOUSE"+string(rune('0'+n))]
	absolute := a.X != nil || a.Y != nil
	if (a.X == nil) != (a.Y == nil) || (a.ToX == nil) != (a.ToY == nil) {
		return key{}, live.Errorf(live.CodeInvalid, "give x and y together, and toX and toY together")
	}
	switch a.Action {
	case "move":
		if absolute == (a.DX != 0 || a.DY != 0) || abs(a.DX) > maxMoveDelta || abs(a.DY) > maxMoveDelta {
			return key{}, live.Errorf(live.CodeInvalid, "move needs either x and y (client area) or dx and dy (at most %d)", maxMoveDelta)
		}
	case "click":
		if a.Clicks < 0 || a.Clicks > 3 {
			return key{}, live.Errorf(live.CodeInvalid, "clicks is 1 to 3")
		}
	case "wheel":
		if a.Delta == 0 || abs(a.Delta) > maxWheel {
			return key{}, live.Errorf(live.CodeInvalid, "wheel needs delta between -%d and %d notches", maxWheel, maxWheel)
		}
	case "drag":
		if !absolute || a.ToX == nil || a.DurationMs < 0 || time.Duration(a.DurationMs)*time.Millisecond > maxDrag {
			return key{}, live.Errorf(live.CodeInvalid, "drag needs x, y, toX and toY, and durationMs up to %d", maxDrag.Milliseconds())
		}
	default:
		return key{}, live.Errorf(live.CodeInvalid, "action must be move, click, wheel or drag")
	}
	return button, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// moveTo puts the cursor at a point of the game's client area.
func (i *input) moveTo(ctx context.Context, win window, x, y int) error {
	area, err := i.sys.Client(win.Handle)
	if err != nil {
		return err
	}
	if x < 0 || y < 0 || x >= area.W || y >= area.H {
		return live.Errorf(live.CodeInvalid, "(%d,%d) is outside the game's client area of %dx%d pixels", x, y, area.W, area.H)
	}
	return i.emit(ctx, win, inputEvent{Kind: evMouseTo, X: area.X + x, Y: area.Y + y})
}

func (i *input) mouse(ctx context.Context, a mouseArgs) (err error) {
	button, err := a.validate()
	if err != nil {
		return err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	win, err := i.acquire(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			i.releaseAll()
		}
	}()
	if a.Action != "move" && a.Action != "drag" && a.X != nil {
		if err := i.moveTo(ctx, win, *a.X, *a.Y); err != nil {
			return err
		}
	}
	switch a.Action {
	case "move":
		if a.X != nil {
			return i.moveTo(ctx, win, *a.X, *a.Y)
		}
		return i.emit(ctx, win, inputEvent{Kind: evMouseMove, X: a.DX, Y: a.DY})
	case "wheel":
		return i.emit(ctx, win, inputEvent{Kind: evWheel, Delta: a.Delta})
	case "click":
		for n := max(a.Clicks, 1); n > 0; n-- {
			if err := i.down(ctx, win, button); err != nil {
				return err
			}
			if !sleep(ctx, tapHold) {
				return ctx.Err()
			}
			if err := i.up(ctx, win, button); err != nil {
				return err
			}
			if n > 1 && !sleep(ctx, tapHold) {
				return ctx.Err()
			}
		}
		return nil
	}
	return i.drag(ctx, win, button, a)
}

func (i *input) drag(ctx context.Context, win window, button key, a mouseArgs) error {
	if err := i.moveTo(ctx, win, *a.X, *a.Y); err != nil {
		return err
	}
	if err := i.down(ctx, win, button); err != nil {
		return err
	}
	duration := time.Duration(a.DurationMs) * time.Millisecond
	if duration == 0 {
		duration = 300 * time.Millisecond
	}
	for step := 1; step <= dragSteps; step++ {
		if !sleep(ctx, duration/dragSteps) {
			return ctx.Err()
		}
		x, y := *a.X+(*a.ToX-*a.X)*step/dragSteps, *a.Y+(*a.ToY-*a.Y)*step/dragSteps
		if err := i.moveTo(ctx, win, x, y); err != nil {
			return err
		}
	}
	return i.up(ctx, win, button)
}
