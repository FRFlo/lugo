package game

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"sync"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

type fakeWorkspace struct{}

func (fakeWorkspace) Root() string               { return "" }
func (fakeWorkspace) Resources() []live.Resource { return nil }
func (fakeWorkspace) Symbols() []live.Symbol     { return nil }
func (fakeWorkspace) ResourceOf(string) string   { return "" }
func (fakeWorkspace) Resolve(string) string      { return "" }

var (
	gameWin    = window{Handle: 100, PID: 10, Class: gameClass, Exe: "FiveM_b3258_GTAProcess.exe", Title: "FiveM"}
	notepadWin = window{Handle: 200, PID: 99, Class: "Notepad", Exe: "notepad.exe", Title: "notes"}
)

// fakeSys is a desktop with a scripted game.
type fakeSys struct {
	mu         sync.Mutex
	procs      []process
	wins       []window
	fg         window
	area       rect
	focusable  bool
	terminated []uint32
	opened     [][2]string
	onOpen     func(*fakeSys, string, string)
}

func runningGame() *fakeSys {
	return &fakeSys{
		procs:     []process{{10, "FiveM_b3258_GTAProcess.exe"}, {11, "FiveM.exe"}, {99, "notepad.exe"}},
		wins:      []window{gameWin, notepadWin},
		fg:        gameWin,
		area:      rect{10, 20, 200, 100},
		focusable: true,
	}
}

func (f *fakeSys) Processes() ([]process, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]process(nil), f.procs...), nil
}

func (f *fakeSys) Windows() ([]window, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]window(nil), f.wins...), nil
}

func (f *fakeSys) Foreground() (window, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fg, nil
}

func (f *fakeSys) setForeground(w window) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fg = w
}

func (f *fakeSys) Focus(h uintptr) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.focusable {
		for _, w := range f.wins {
			if w.Handle == h {
				f.fg = w
			}
		}
	}
	return nil
}

func (f *fakeSys) Client(uintptr) (rect, error) { return f.area, nil }

func (f *fakeSys) Terminate(pid uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.terminated = append(f.terminated, pid)
	f.procs = filter(f.procs, func(p process) bool { return p.PID != pid })
	f.wins = filter(f.wins, func(w window) bool { return w.PID != pid })
	return nil
}

func (f *fakeSys) Open(target, args string) error {
	f.mu.Lock()
	f.opened = append(f.opened, [2]string{target, args})
	hook := f.onOpen
	f.mu.Unlock()
	if hook != nil {
		hook(f, target, args)
	}
	return nil
}

func filter[T any](list []T, keep func(T) bool) []T {
	var out []T
	for _, v := range list {
		if keep(v) {
			out = append(out, v)
		}
	}
	return out
}

// start makes the game appear.
func (f *fakeSys) start() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.procs = append(f.procs, process{10, "FiveM_b3258_GTAProcess.exe"}, process{11, "FiveM.exe"})
	f.wins = append(f.wins, gameWin)
	f.fg = gameWin
}

type injected struct {
	ev        inputEvent
	gameFront bool
}

type fakeInput struct {
	sys  *fakeSys
	mu   sync.Mutex
	log  []injected
	hook func(n int, ev inputEvent) // called after the n-th event
}

func (f *fakeInput) Inject(ev inputEvent) error {
	fg, _ := f.sys.Foreground()
	f.mu.Lock()
	f.log = append(f.log, injected{ev, isGameWindow(fg)})
	n, hook := len(f.log), f.hook
	f.mu.Unlock()
	if hook != nil {
		hook(n, ev)
	}
	return nil
}

func (f *fakeInput) events() []injected {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]injected(nil), f.log...)
}

type fakeGrab struct {
	mu    sync.Mutex
	rects []rect
	img   func(n int, r rect) *image.RGBA
}

func (f *fakeGrab) Grab(r rect) (*image.RGBA, error) {
	f.mu.Lock()
	f.rects = append(f.rects, r)
	n := len(f.rects)
	f.mu.Unlock()
	return f.img(n, r), nil
}

// gradient is a picture that is neither black nor uniform.
func gradient(n int, r rect) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, r.W, r.H))
	for y := 0; y < r.H; y++ {
		for x := 0; x < r.W; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 255 / r.W), uint8(y * 255 / r.H), uint8(n * 40), 255})
		}
	}
	return img
}

type fakeHotkeys struct {
	err   error
	press func()
}

func (f *fakeHotkeys) Listen(_ context.Context, press func()) error {
	f.press = press
	return f.err
}

type rig struct {
	m     *manager
	env   *live.Env
	sys   *fakeSys
	in    *fakeInput
	grab  *fakeGrab
	keys  *fakeHotkeys
	cfg   *live.Config
	state *companionState
}

// companionState backs a fake player.state action.
type companionState struct {
	mu        sync.Mutex
	connected bool
	spawned   bool
}

func (c *companionState) set(connected, spawned bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.connected, c.spawned = connected, spawned
}

func newRig(t *testing.T, consoleAddress string) *rig {
	t.Helper()
	data, _ := json.Marshal(t.TempDir())
	config := `{"environment":"development","dataDir":` + string(data) + `,"server":{"address":"127.0.0.1:30120"},"clients":[{"name":"me","identifier":"license:1","consoleAddress":"` + consoleAddress + `"}]}`
	cfg, err := live.ParseConfig([]byte(config))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	timeline := live.NewTimeline()
	env := &live.Env{Config: cfg, Registry: live.NewRegistry(cfg.Limits, timeline), Timeline: timeline, Workspace: fakeWorkspace{}, Context: ctx}
	r := &rig{env: env, sys: runningGame(), grab: &fakeGrab{img: gradient}, keys: &fakeHotkeys{}, cfg: cfg, state: &companionState{}}
	r.in = &fakeInput{sys: r.sys}
	r.m = newManager(env, platform{supported: true, sys: r.sys, in: r.in, grab: r.grab, keys: r.keys})
	r.m.timing = timing{poll: 5 * time.Millisecond, hungGrace: 30 * time.Millisecond, startGrace: 300 * time.Millisecond, connectRetry: 60 * time.Millisecond}
	r.m.emergency.start(ctx, r.keys)
	env.Registry.Add(live.Action{Name: "player.state", Input: json.RawMessage(`{"type":"object"}`), ReadOnly: true,
		Run: func(context.Context, json.RawMessage) (any, error) {
			r.state.mu.Lock()
			defer r.state.mu.Unlock()
			if !r.state.connected {
				return nil, live.Errorf(live.CodeUnavailable, "the client is not connected")
			}
			return map[string]any{"spawned": r.state.spawned}, nil
		}})
	env.Registry.Add(r.m.actions()...)
	return r
}

func (r *rig) target() *target { return r.m.targets["me"] }

func (r *rig) call(t *testing.T, name, args string) (any, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return r.env.Registry.Call(ctx, name, json.RawMessage(args))
}
