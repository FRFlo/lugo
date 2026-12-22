package game

import (
	"context"
	"encoding/json"
	"net"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

func TestActionSchemasAndFlags(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	seen := map[string]live.Action{}
	for _, a := range r.m.actions() {
		var schema struct {
			Type                 string `json:"type"`
			AdditionalProperties bool   `json:"additionalProperties"`
		}
		if err := json.Unmarshal(a.Input, &schema); err != nil || schema.Type != "object" || schema.AdditionalProperties {
			t.Errorf("%s: bad schema %s: %v", a.Name, a.Input, err)
		}
		if !a.Local {
			t.Errorf("%s is not local", a.Name)
		}
		seen[a.Name] = a
	}
	if len(seen) != 14 || !seen["game.ensure_ready"].Restart || !seen["game.launch"].Restart || !seen["game.status"].ReadOnly || seen["game.key"].ReadOnly {
		t.Fatalf("actions = %d", len(seen))
	}
}

func TestDecidePolicy(t *testing.T) {
	m := &manager{timing: timing{hungGrace: time.Second, startGrace: 10 * time.Second, connectRetry: 5 * time.Second}}
	now := time.Now()
	running := snapshot{Processes: []process{{10, "FiveM_b3258_GTAProcess.exe"}}, Window: &window{}}
	for name, tc := range map[string]struct {
		snap  snapshot
		conn  connection
		state ensureState
		want  step
	}{
		"passing dialog":       {snapshot{Processes: running.Processes, Crashed: true}, connection{}, ensureState{}, stepWait},
		"crash dialog":         {snapshot{Processes: running.Processes, Crashed: true}, connection{}, ensureState{dialogSince: now.Add(-time.Minute)}, stepRestart},
		"not running":          {snapshot{}, connection{known: true}, ensureState{}, stepLaunch},
		"just launched":        {snapshot{}, connection{known: true}, ensureState{lastOpen: now}, stepWait},
		"start never finished": {snapshot{}, connection{known: true}, ensureState{lastOpen: now.Add(-time.Minute)}, stepLaunch},
		"no window yet":        {snapshot{Processes: running.Processes}, connection{}, ensureState{windowSince: now}, stepWait},
		"no window for long":   {snapshot{Processes: running.Processes}, connection{}, ensureState{windowSince: now.Add(-time.Minute)}, stepRestart},
		"hung briefly":         {snapshot{Processes: running.Processes, Window: &window{Hung: true}}, connection{}, ensureState{hungSince: now}, stepWait},
		"hung for long":        {snapshot{Processes: running.Processes, Window: &window{Hung: true}}, connection{}, ensureState{hungSince: now.Add(-time.Minute)}, stepRestart},
		"disconnected":         {running, connection{known: true}, ensureState{}, stepConnect},
		"connect in progress":  {running, connection{known: true}, ensureState{lastOpen: now}, stepWait},
		"connect retry":        {running, connection{known: true}, ensureState{lastOpen: now.Add(-time.Minute)}, stepConnect},
		"loading":              {running, connection{known: true, connected: true}, ensureState{}, stepWait},
		"ready":                {running, connection{known: true, connected: true, spawned: true}, ensureState{}, stepReady},
	} {
		if got, why := m.decide(tc.snap, tc.conn, &tc.state, now); got != tc.want || why == "" {
			t.Errorf("%s: step = %d (%s), want %d", name, got, why, tc.want)
		}
	}
}

func TestAddressRestriction(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	for address, want := range map[string]string{"": "", "127.0.0.1:30120": "", "LOCALHOST:40000": "", "[::1]:30120": "", "evil.example.com:30120": live.CodeNotAllowed,
		"127.0.0.1:30120/../x": live.CodeInvalid, "a b": live.CodeInvalid, "x;calc": live.CodeInvalid} {
		got, err := r.m.address(address)
		if want == "" && err != nil || want != "" && code(err) != want {
			t.Errorf("%q: %q, %v", address, got, err)
		}
	}
	if got, _ := r.m.address(""); got != "127.0.0.1:30120" {
		t.Errorf("default = %q", got)
	}
	r.env.Config.Server.Address = ""
	if _, err := r.m.address(""); code(err) != live.CodeNotConfigured {
		t.Errorf("no address: %v", err)
	}
	if _, err := r.m.address("cfx.re:30120"); code(err) != live.CodeNotAllowed {
		t.Errorf("remote without configuration: %v", err)
	}
}

func TestStatusReportsTheGame(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.state.set(true, true)
	out, err := r.call(t, "game.status", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	s := out.(statusResult)
	if !s.Running || len(s.Processes) != 3-1 || s.Window == nil || !s.Window.Foreground || s.Window.Width != 200 || s.Connection != "connected" || s.Spawned == nil || !*s.Spawned || s.Console.Reachable {
		t.Fatalf("status = %+v", s)
	}
	r.sys.mu.Lock()
	r.sys.procs, r.sys.wins = nil, nil
	r.sys.mu.Unlock()
	s2, _ := r.call(t, "game.status", `{}`)
	if st := s2.(statusResult); st.Running || st.Connection != "disconnected" {
		t.Fatalf("stopped game: %+v", st)
	}
}

// launchingGame makes Open start the game, which then connects by itself.
func (r *rig) launchingGame(connectedAfter bool) {
	r.sys.mu.Lock()
	r.sys.procs, r.sys.wins, r.sys.fg = nil, nil, window{}
	r.sys.onOpen = func(f *fakeSys, _, _ string) {
		f.start()
		r.state.set(connectedAfter, connectedAfter)
	}
	r.sys.mu.Unlock()
}

func TestConnectLaunchesAndConfirmsThroughTheCompanion(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.launchingGame(true)
	out, err := r.m.connect(context.Background(), r.target(), "127.0.0.1:30120", time.Second)
	if err != nil || !out.Connected || !out.Spawned || out.AlreadyConnected {
		t.Fatalf("%+v, %v", out, err)
	}
	if len(r.sys.opened) != 1 || r.sys.opened[0] != [2]string{"fivem://connect/127.0.0.1:30120", ""} {
		t.Fatalf("opened = %v", r.sys.opened)
	}
}

func TestConnectDoesNotHopeForTheBest(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.launchingGame(false)
	_, err := r.m.connect(context.Background(), r.target(), "127.0.0.1:30120", 80*time.Millisecond)
	if code(err) != live.CodeTimeout {
		t.Fatalf("err = %v", err)
	}
	// Without a companion nothing can be confirmed.
	r.env.Registry = live.NewRegistry(r.cfg.Limits, r.env.Timeline)
	if _, err := r.m.connect(context.Background(), r.target(), "127.0.0.1:30120", 80*time.Millisecond); code(err) != live.CodeNotConfigured {
		t.Fatalf("no companion: %v", err)
	}
}

func TestConnectWhenAlreadyConnectedDoesNothing(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.state.set(true, true)
	out, err := r.m.connect(context.Background(), r.target(), "127.0.0.1:30120", time.Second)
	if err != nil || !out.AlreadyConnected || len(r.sys.opened) != 0 {
		t.Fatalf("%+v %v opened=%v", out, err, r.sys.opened)
	}
}

func TestLaunchUsesTheConfiguredExecutable(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.launchingGame(false)
	r.target().cfg.Game = `C:\FiveM\FiveM.exe`
	out, err := r.m.launch(context.Background(), r.target(), "127.0.0.1:30120", time.Second)
	if err != nil || !out.Launched || !out.Running {
		t.Fatalf("%+v %v", out, err)
	}
	if got := r.sys.opened[0]; got != [2]string{`C:\FiveM\FiveM.exe`, "fivem://connect/127.0.0.1:30120"} {
		t.Fatalf("opened = %v", got)
	}
	// Already running: nothing is started again.
	out, _ = r.m.launch(context.Background(), r.target(), "127.0.0.1:30120", time.Second)
	if out.Launched || !out.Running || len(r.sys.opened) != 1 {
		t.Fatalf("second launch: %+v", out)
	}
}

func TestEnsureReadyRecoversFromACrash(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.sys.mu.Lock()
	r.sys.procs = []process{{10, "FiveM_b3258_GTAProcess.exe"}, {11, "CitizenFX_SubProcess_DumpServer.exe"}, {99, "notepad.exe"}}
	r.sys.wins = []window{gameWin, {Handle: 300, PID: 11, Class: dialogClass, Exe: "CitizenFX_SubProcess_DumpServer.exe"}, notepadWin}
	r.sys.mu.Unlock()
	r.state.set(false, false)
	r.sys.onOpen = func(f *fakeSys, _, _ string) {
		f.start()
		r.state.set(true, true)
	}
	out, err := r.m.ensureReady(context.Background(), r.target(), "127.0.0.1:30120", 2*time.Second)
	if err != nil || !out.Ready || len(out.Steps) != 1 || !strings.HasPrefix(out.Steps[0], "restart: a crash dialog") {
		t.Fatalf("%+v, %v", out, err)
	}
	slices.Sort(r.sys.terminated)
	if !slices.Equal(r.sys.terminated, []uint32{10, 11}) {
		t.Fatalf("terminated %v: only FiveM processes may be", r.sys.terminated)
	}
}

func TestEnsureReadyReconnectsAndWaitsForTheSpawn(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.state.set(false, false)
	r.sys.onOpen = func(*fakeSys, string, string) {
		r.state.set(true, false)
		time.AfterFunc(40*time.Millisecond, func() { r.state.set(true, true) })
	}
	out, err := r.m.ensureReady(context.Background(), r.target(), "127.0.0.1:30120", 2*time.Second)
	if err != nil || !out.Ready || len(out.Steps) != 1 || !strings.HasPrefix(out.Steps[0], "connect") || len(r.sys.terminated) != 0 {
		t.Fatalf("%+v, %v, terminated=%v", out, err, r.sys.terminated)
	}
}

func TestEnsureReadyReplacesAHungGame(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.state.set(true, true)
	hung := gameWin
	hung.Hung = true
	r.sys.mu.Lock()
	r.sys.wins = []window{hung}
	r.sys.mu.Unlock()
	r.sys.onOpen = func(f *fakeSys, _, _ string) { f.start() }
	out, err := r.m.ensureReady(context.Background(), r.target(), "127.0.0.1:30120", 2*time.Second)
	if err != nil || !out.Ready || !strings.Contains(strings.Join(out.Steps, ";"), "does not respond") {
		t.Fatalf("%+v, %v", out, err)
	}
}

func TestEnsureReadyGivesUpAfterRepeatedFailures(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.launchingGame(false)
	r.sys.onOpen = func(f *fakeSys, _, _ string) {
		f.start()
		f.mu.Lock()
		f.wins = []window{{Handle: 300, PID: 11, Class: dialogClass, Exe: "FiveM.exe"}}
		f.mu.Unlock()
	}
	_, err := r.m.ensureReady(context.Background(), r.target(), "127.0.0.1:30120", 5*time.Second)
	if code(err) != live.CodeFailed || len(r.sys.opened) != maxLaunches {
		t.Fatalf("err = %v, opened %d times", err, len(r.sys.opened))
	}
}

func TestCloseQuitsGracefullyWithoutTerminating(t *testing.T) {
	server := startDevCon(t)
	r := newRig(t, server.addr())
	server.onCommand = func(_ net.Conn, command string) {
		if command == "quit" {
			r.sys.mu.Lock()
			r.sys.procs, r.sys.wins = []process{{99, "notepad.exe"}}, nil
			r.sys.mu.Unlock()
		}
	}
	out, err := r.m.close(context.Background(), r.target(), time.Second)
	if err != nil || out.Method != "quit" || !out.Closed || len(r.sys.terminated) != 0 {
		t.Fatalf("%+v, %v, terminated=%v", out, err, r.sys.terminated)
	}
}

func TestCloseTerminatesOnlyFiveMAfterTheDeadline(t *testing.T) {
	server := startDevCon(t) // answers, but the game ignores quit
	r := newRig(t, server.addr())
	out, err := r.m.close(context.Background(), r.target(), 50*time.Millisecond)
	if err != nil || out.Method != "terminated" || !out.Closed {
		t.Fatalf("%+v, %v", out, err)
	}
	slices.Sort(r.sys.terminated)
	if !slices.Equal(r.sys.terminated, []uint32{10, 11}) {
		t.Fatalf("terminated %v", r.sys.terminated)
	}
	if out, _ := r.m.close(context.Background(), r.target(), time.Second); out.Method != "not_running" {
		t.Fatalf("second close: %+v", out)
	}
}

func TestCloseTerminatesImmediatelyWhenTheConsoleIsUnreachable(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	start := time.Now()
	out, err := r.m.close(context.Background(), r.target(), time.Minute)
	if err != nil || out.Method != "terminated" || time.Since(start) > 2*time.Second {
		t.Fatalf("%+v, %v after %s", out, err, time.Since(start))
	}
}

func TestDisconnectIsConfirmed(t *testing.T) {
	server := startDevCon(t)
	r := newRig(t, server.addr())
	r.state.set(true, true)
	server.onCommand = func(_ net.Conn, command string) {
		if command == "disconnect" {
			r.state.set(false, false)
		}
	}
	out, err := r.m.disconnect(context.Background(), r.target())
	if err != nil || !out.Disconnected {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestEverythingIsUnsupportedOffWindows(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.m.p = newPlatform()
	if _, err := r.call(t, "game.launch", `{}`); runtime.GOOS != "windows" && code(err) != live.CodeUnsupported {
		t.Fatalf("err = %v", err)
	}
}

// Declaring a client needs the identifier the server sees once it has joined.
func TestFirstJoinNeedsNoDeclaredClient(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.cfg.Clients = nil
	r.m = newManager(r.env, r.m.p)
	r.m.timing.poll = 5 * time.Millisecond
	actions := map[string]live.Action{}
	for _, a := range r.m.actions() {
		actions[a.Name] = a
	}
	run := func(name, args string) (map[string]any, error) {
		result, err := actions[name].Run(t.Context(), json.RawMessage(args))
		data, _ := json.Marshal(result)
		var out map[string]any
		_ = json.Unmarshal(data, &out)
		return out, err
	}
	for _, name := range []string{"game.launch", "game.connect"} {
		out, err := run(name, `{"address":"127.0.0.1:30130"}`)
		if next, _ := out["next"].(string); err != nil || !strings.Contains(next, "lugo_players") || out["connected"] == true {
			t.Fatalf("%s: %v %v", name, out, err)
		}
	}
	if out, err := run("game.status", `{}`); err != nil || out["running"] != true || out["connection"] != "unknown" {
		t.Fatalf("status: %v %v", out, err)
	}
	// Observing and controlling the player still needs a declared client.
	for name, args := range map[string]string{"game.capture": `{}`, "game.key": `{"keys":"W"}`, "game.command": `{"command":"x"}`, "game.logs": `{}`, "game.launch": `{"client":"other"}`} {
		if _, err := run(name, args); err == nil {
			t.Errorf("%s is allowed without a declared client", name)
		}
	}
	if _, err := run("game.connect", `{"address":"203.0.113.1:30120"}`); live.AsError(err).Code != live.CodeNotAllowed {
		t.Errorf("another host: %v", err)
	}
}

func TestLaunchStopsAtFiveMsRefusal(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	refusal := window{Handle: 300, PID: 42, Class: dialogClass, Exe: "Launcher.exe", Title: "FiveM Error"}
	r.sys.mu.Lock()
	r.sys.procs, r.sys.wins, r.sys.fg = []process{{42, "Launcher.exe"}}, nil, window{}
	r.sys.onOpen = func(f *fakeSys, _, _ string) {
		f.mu.Lock()
		f.wins = append(f.wins, refusal, notepadWin)
		f.mu.Unlock()
	}
	r.sys.mu.Unlock()
	start := time.Now()
	out, err := r.m.launch(context.Background(), r.target(), "127.0.0.1:30120", 10*time.Second)
	if code(err) != live.CodeFailed || !strings.Contains(err.Error(), `"FiveM Error"`) || !out.Launched || out.Running {
		t.Fatalf("%+v %v", out, err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("waited %s for a dialog already on screen", time.Since(start))
	}
	s, _ := r.call(t, "game.status", `{}`)
	if st := s.(statusResult); st.Running || !st.CrashDialog {
		t.Fatalf("status: %+v", st)
	}
	// Other programs' dialogs are not FiveM's.
	r.sys.mu.Lock()
	r.sys.wins = []window{{Handle: 301, PID: 99, Class: dialogClass, Exe: "notepad.exe", Title: "Save as"}}
	r.sys.mu.Unlock()
	if snap, _ := r.m.snapshot(); snap.Crashed {
		t.Fatal("a notepad dialog counts as a FiveM crash")
	}
}

func TestLaunchWaitsThroughAGameBuildSwitch(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	prompt := window{Handle: 302, PID: 11, Class: dialogClass, Exe: "FiveM.exe", Title: "FiveM"}
	newBuild := window{Handle: 101, PID: 12, Class: gameClass, Exe: "FiveM_b3889_GTAProcess.exe", Title: "FiveM"}
	r.m.timing.hungGrace = 5 * time.Second
	r.sys.mu.Lock()
	r.sys.procs, r.sys.wins, r.sys.fg = nil, nil, window{}
	r.sys.onOpen = func(f *fakeSys, _, _ string) {
		f.mu.Lock()
		f.procs, f.wins = []process{{11, "FiveM.exe"}}, []window{prompt}
		f.mu.Unlock()
		// FiveM counts down, then comes back on the build the server asks for.
		time.AfterFunc(20*time.Millisecond, func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.procs = []process{{11, "FiveM.exe"}, {12, "FiveM_b3889_GTAProcess.exe"}}
			f.wins = []window{newBuild}
		})
	}
	r.sys.mu.Unlock()
	out, err := r.m.launch(context.Background(), r.target(), "127.0.0.1:30120", 3*time.Second)
	if err != nil || !out.Running {
		t.Fatalf("%+v %v", out, err)
	}
	if snap, _ := r.m.snapshot(); snap.Window == nil || snap.Window.Exe != newBuild.Exe || snap.Crashed {
		t.Fatalf("after the switch: %+v", snap)
	}
}

// A running game may ignore a fivem://connect link (after "Disconnected by
// server", for one) but always obeys its console, like F8 connect.
func TestConnectTellsARunningGameThroughItsConsole(t *testing.T) {
	server := startDevCon(t)
	r := newRig(t, server.addr())
	r.sys.mu.Lock()
	r.sys.onOpen = nil
	r.sys.mu.Unlock()
	r.state.set(false, false)
	sent := make(chan string, 1)
	go func() {
		sent <- <-server.commands
		r.state.set(true, true)
	}()
	out, err := r.m.connect(context.Background(), r.target(), "127.0.0.1:30120", 2*time.Second)
	if err != nil || !out.Connected || out.Method != "console" || len(r.sys.opened) != 0 {
		t.Fatalf("%+v %v opened=%v", out, err, r.sys.opened)
	}
	if got := <-sent; got != "connect 127.0.0.1:30120" {
		t.Fatalf("console got %q", got)
	}
}

func TestConnectFallsBackToTheLinkWhenTheConsoleIsSilent(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.sys.mu.Lock()
	r.sys.onOpen = func(*fakeSys, string, string) { r.state.set(true, true) }
	r.sys.mu.Unlock()
	r.state.set(false, false)
	out, err := r.m.connect(context.Background(), r.target(), "127.0.0.1:30120", 2*time.Second)
	if err != nil || out.Method != "link" || len(r.sys.opened) != 1 {
		t.Fatalf("%+v %v opened=%v", out, err, r.sys.opened)
	}
}
