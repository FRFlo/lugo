// Package game controls the FiveM client of a development machine: its
// process, its console, keyboard and mouse input, screenshots and short videos.
// The game runs on Windows only; other systems report "unsupported".
package game

import (
	"net"
	"runtime"
	"sync"

	"github.com/FRFlo/lugo/live"
)

const defaultConsole = "127.0.0.1:29200"

type target struct {
	cfg     live.ClientConfig
	console *gameConsole
	input   *input
	rec     recorder
}

type manager struct {
	env       *live.Env
	p         platform
	emergency *emergency
	timing    timing
	mu        sync.Mutex
	targets   map[string]*target
	// local is the game of this computer while no client is declared. It only
	// serves to join a first time, since declaring a client needs the identifier
	// that the server sees then.
	local *target
}

func Register(env *live.Env) error {
	m := newManager(env, newPlatform())
	m.start()
	env.Registry.Add(m.actions()...)
	return nil
}

func newManager(env *live.Env, p platform) *manager {
	m := &manager{env: env, p: p, timing: defaultTiming, targets: map[string]*target{}}
	m.emergency = &emergency{registry: env.Registry, timeline: env.Timeline}
	if env.Config == nil {
		return m
	}
	if len(env.Config.Clients) == 0 {
		m.local = &target{console: newGameConsole(env, "", defaultConsole), input: newInput(env.Context, p)}
	}
	for _, cfg := range env.Config.Clients {
		m.targets[cfg.Name] = &target{
			cfg:     cfg,
			console: newGameConsole(env, cfg.Name, cfg.ConsoleAddress),
			input:   newInput(env.Context, p),
		}
	}
	return m
}

// start launches the background work. Nothing here blocks on the game.
func (m *manager) start() {
	if m.env.Config == nil {
		return
	}
	local := false
	for _, t := range m.targets {
		local = local || t.cfg.Agent == nil
		// A reader is only useful where the console can be reached: on Windows,
		// or through a tunnel to a port that is not the default one.
		if t.cfg.Agent == nil && (runtime.GOOS == "windows" || t.cfg.ConsoleAddress != defaultConsole) {
			go t.console.run(m.env.Context)
		}
	}
	if m.p.supported && local {
		m.emergency.start(m.env.Context, m.p.keys)
	}
	m.releaseOnStop()
}

// releaseOnStop makes the emergency stop let go of every key and stop recording.
func (m *manager) releaseOnStop() {
	m.env.Registry.OnStop(func() {
		for _, t := range m.targets {
			t.input.releaseAll()
			t.rec.halt()
		}
	})
}

func (m *manager) client(name string) (*target, error) {
	cfg, err := m.env.Config.Client(name)
	if err != nil {
		return nil, err
	}
	return m.targets[cfg.Name], nil
}

// clientOrLocal also accepts the game of this computer before any client is
// declared.
func (m *manager) clientOrLocal(name string) (*target, error) {
	if m.local != nil && name == "" {
		return m.local, nil
	}
	return m.client(name)
}

func (t *target) undeclared() bool { return t.cfg.Name == "" }

// declareNext is what follows a first join.
const declareNext = "No client is declared, so the connection cannot be confirmed. Once the player has joined, run the server console command lugo_players, ask the user which one they are, then call lugo_setup_apply with clients."

func (m *manager) requireSystem() error {
	if !m.p.supported {
		return errUnsupportedGame
	}
	return nil
}

var errUnsupportedGame = live.Errorf(live.CodeUnsupported, "the game client can only be controlled on Windows")

// hostIsLoopback reports whether an address designates this computer.
func hostIsLoopback(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	return live.IsLoopback(host)
}

func (m *manager) note(t *target, name, text string) {
	m.env.Timeline.Append(live.Entry{Source: live.SourceClient, Kind: live.KindState, Client: t.cfg.Name, Name: name, Text: text})
}
