package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

func TestWithoutProviderOnlyCommandFallsBack(t *testing.T) {
	s := newService(t, nil, nil)
	for _, action := range []string{"server.start", "server.stop", "server.restart", "server.kill", "server.ensure_up"} {
		err := call(t, s, action, `{}`, nil)
		if code(err) != live.CodeNotConfigured || live.AsError(err).Hint == "" {
			t.Errorf("%s: %v", action, err)
		}
	}
	if err := call(t, s, "server.command", `{"command":"status"}`, nil); code(err) != live.CodeNotConfigured {
		t.Errorf("command without companion: %v", err)
	}
	companion := &fakeCompanion{}
	s.env.Companion = companion
	var out commandResult
	if err := call(t, s, "server.command", `{"command":"status","windowMs":0}`, &out); err != nil || !out.Sent || companion.method != "server.command" {
		t.Fatalf("fallback: %+v %v %+v", out, err, companion)
	}
}

type fakeCompanion struct {
	method string
	params any
}

func (c *fakeCompanion) Server(_ context.Context, method string, params, _ any) error {
	c.method, c.params = method, params
	return nil
}
func (c *fakeCompanion) Client(context.Context, string, string, any, any) error { return nil }

func TestCommandValidation(t *testing.T) {
	p := &fakeProvider{}
	s := newService(t, nil, p)
	for _, bad := range []string{`""`, `"a\nb"`, `"a\rb"`, `"a\u0000b"`, `"   "`, `"` + strings.Repeat("x", 5000) + `"`} {
		if err := call(t, s, "server.command", `{"command":`+bad+`}`, nil); code(err) != live.CodeInvalid {
			t.Errorf("%.20s: %v", bad, err)
		}
	}
	if len(p.commands) != 0 {
		t.Fatalf("sent %v", p.commands)
	}
	if err := call(t, s, "server.command", `{"command":"x","extra":1}`, nil); code(err) != live.CodeInvalid {
		t.Errorf("unknown field accepted: %v", err)
	}
}

func TestCommandReturnsObservedOutput(t *testing.T) {
	p := &fakeProvider{}
	s := newService(t, nil, p)
	s.feed("old line\n")
	go func() {
		time.Sleep(20 * time.Millisecond)
		s.feed("^2Started resource garage\npartial")
		s.feed(" line\n")
	}()
	var out commandResult
	if err := call(t, s, "server.command", `{"command":"ensure garage","windowMs":200}`, &out); err != nil {
		t.Fatal(err)
	}
	if len(p.commands) != 1 || p.commands[0] != "ensure garage" {
		t.Fatalf("commands = %v", p.commands)
	}
	if strings.Join(out.Output, "|") != "Started resource garage|partial line" || !strings.Contains(out.OutputNote, "Best effort") {
		t.Fatalf("output = %+v", out)
	}
}

func TestConsoleErrorsReachTimeline(t *testing.T) {
	s := newService(t, nil, &fakeProvider{})
	s.feed("^1SCRIPT ERROR: @garage/server/main.lua:12: boom^7\n> f (@garage/server/main.lua:12)\nnext\n")
	s.mu.Lock()
	s.lastFeed = time.Now().Add(-time.Second)
	s.mu.Unlock()
	go s.flushLoop(s.env.Context)
	if _, err := s.env.Timeline.Wait(timeout(t), 0, func(e live.Entry) bool { return e.Text == "next" }); err != nil {
		t.Fatal(err)
	}
	var out struct{ Entries []live.Entry }
	if err := call(t, s, "server.logs", `{"kind":"error"}`, &out); err != nil || len(out.Entries) != 1 {
		t.Fatalf("%v %+v", err, out)
	}
	e := out.Entries[0]
	if e.Source != live.SourceServer || e.Resource != "garage" || e.Line != 12 || e.File != "resolved:garage/server/main.lua" || !strings.Contains(string(e.Data), "stack") {
		t.Fatalf("entry = %+v", e)
	}
}

func timeout(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestLogsCursorAndTail(t *testing.T) {
	s := newService(t, nil, nil)
	for _, text := range []string{"a", "b", "c", "d"} {
		s.append(live.Entry{Kind: live.KindLog, Text: text})
	}
	s.env.Timeline.Append(live.Entry{Source: live.SourceClient, Kind: live.KindLog, Text: "client"})
	var out struct {
		Entries []live.Entry
		Cursor  uint64
	}
	if err := call(t, s, "server.logs", `{"limit":2}`, &out); err != nil || len(out.Entries) != 2 || out.Entries[0].Text != "c" {
		t.Fatalf("tail = %+v %v", out, err)
	}
	var first struct {
		Entries []live.Entry
		Cursor  uint64
	}
	_ = call(t, s, "server.logs", `{"cursor":0,"limit":2}`, &first)
	if len(first.Entries) != 2 || first.Entries[0].Text != "a" {
		t.Fatalf("first = %+v", first)
	}
	var rest struct{ Entries []live.Entry }
	_ = call(t, s, "server.logs", `{"cursor":`+itoa(first.Cursor)+`}`, &rest)
	if len(rest.Entries) != 2 || rest.Entries[1].Text != "d" {
		t.Fatalf("rest = %+v", rest)
	}
	if err := call(t, s, "server.logs", `{"pattern":"("}`, nil); code(err) != live.CodeInvalid {
		t.Fatalf("bad pattern: %v", err)
	}
}

func itoa(n uint64) string { return strings.TrimSpace(strings.Trim(jsonNumber(n), `"`)) }

func TestStartWaitsForTheServerToAnswer(t *testing.T) {
	g := newGame(t)
	p := &fakeProvider{}
	p.set(stateOffline, 0)
	p.onPower = func(string) {
		go func() {
			p.set(stateStarting, 0)
			time.Sleep(40 * time.Millisecond)
			g.up.Store(true)
			p.set(stateRunning, time.Second)
			s := p.sink
			s.line("SCRIPT ERROR: @res/a.lua:1: bad\n")
		}()
	}
	s := newService(t, g, p)
	s.p = p
	go s.flushLoop(s.env.Context)
	p.sink = sink{line: s.feed}
	var out lifecycleResult
	if err := call(t, s, "server.start", `{"timeoutSec":5}`, &out); err != nil {
		t.Fatal(err)
	}
	if !out.Done || out.Process == nil || out.Process.State != stateRunning || len(out.StartupErrors) != 1 {
		t.Fatalf("result = %+v", out)
	}
}

func TestStartOnAnsweringServerDoesNothing(t *testing.T) {
	g := newGame(t)
	g.up.Store(true)
	p := &fakeProvider{}
	p.set(stateRunning, time.Minute)
	s := newService(t, g, p)
	var out lifecycleResult
	if err := call(t, s, "server.start", `{}`, &out); err != nil || !out.AlreadyDone || len(p.signals) != 0 {
		t.Fatalf("%+v %v %v", out, err, p.signals)
	}
}

func TestStartTimeoutReportsErrors(t *testing.T) {
	g := newGame(t)
	p := &fakeProvider{}
	p.set(stateOffline, 0)
	s := newService(t, g, p)
	p.onPower = func(string) { s.append(live.Entry{Kind: live.KindError, Text: "fxmanifest broken"}) }
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	_, err := s.run(ctx, "start", 150*time.Millisecond)
	e := live.AsError(err)
	if e.Code != live.CodeTimeout || !strings.Contains(e.Hint, "fxmanifest broken") {
		t.Fatalf("err = %+v", e)
	}
}

func TestRestartNeedsTheOldProcessToGoAway(t *testing.T) {
	g := newGame(t)
	g.up.Store(true)
	p := &fakeProvider{}
	p.set(stateRunning, time.Hour)
	s := newService(t, g, p)

	// The old process keeps answering: nothing proves a restart happened.
	_, err := s.run(context.Background(), "restart", 150*time.Millisecond)
	if code(err) != live.CodeTimeout || !strings.Contains(err.Error(), "never seen going down") {
		t.Fatalf("not observed: %v", err)
	}

	// Observed down, then up again.
	p.onPower = func(string) {
		go func() {
			g.up.Store(false)
			p.set(stateOffline, 0)
			time.Sleep(30 * time.Millisecond)
			g.up.Store(true)
			p.set(stateRunning, time.Second)
		}()
	}
	result, err := s.run(context.Background(), "restart", 2*time.Second)
	if err != nil || !result.Done || result.Process.State != stateRunning {
		t.Fatalf("restart: %+v %v", result, err)
	}
}

func TestRestartTooFastToSeeButUptimeDropped(t *testing.T) {
	g := newGame(t)
	g.up.Store(true)
	p := &fakeProvider{}
	p.set(stateRunning, time.Hour)
	p.onPower = func(string) { p.set(stateRunning, time.Second) }
	s := newService(t, g, p)
	if result, err := s.run(context.Background(), "restart", time.Second); err != nil || !result.Done {
		t.Fatalf("%+v %v", result, err)
	}
}

func TestStopWaitsUntilOffline(t *testing.T) {
	g := newGame(t)
	g.up.Store(true)
	p := &fakeProvider{}
	p.set(stateRunning, time.Hour)
	p.onPower = func(signal string) {
		go func() {
			p.set(stateStopping, 0)
			time.Sleep(30 * time.Millisecond)
			g.up.Store(false)
			p.set(stateOffline, 0)
		}()
	}
	s := newService(t, g, p)
	var out lifecycleResult
	if err := call(t, s, "server.kill", `{"timeoutSec":5}`, &out); err != nil || !out.Done || p.signals[0] != "kill" {
		t.Fatalf("%+v %v %v", out, err, p.signals)
	}
	if err := call(t, s, "server.stop", `{}`, &out); err != nil || !out.AlreadyDone {
		t.Fatalf("stop when offline: %+v %v", out, err)
	}
}

func TestProviderRefusalIsReported(t *testing.T) {
	p := &fakeProvider{powerErr: live.Errorf(live.CodeNotAllowed, "nope")}
	p.set(stateOffline, 0)
	s := newService(t, newGame(t), p)
	if err := call(t, s, "server.start", `{}`, nil); code(err) != live.CodeNotAllowed {
		t.Fatalf("err = %v", err)
	}
}

func TestStartNeedsAnAddress(t *testing.T) {
	p := &fakeProvider{}
	s := newService(t, nil, p)
	if err := call(t, s, "server.start", `{}`, nil); code(err) != live.CodeNotConfigured || len(p.signals) != 0 {
		t.Fatalf("err = %v", err)
	}
}

func TestEnsureUp(t *testing.T) {
	t.Run("healthy", func(t *testing.T) {
		g := newGame(t)
		g.up.Store(true)
		p := &fakeProvider{}
		p.set(stateRunning, time.Minute)
		var out lifecycleResult
		if err := call(t, newService(t, g, p), "server.ensure_up", `{}`, &out); err != nil || out.Action != "none" || !out.Done || len(p.signals) != 0 {
			t.Fatalf("%+v %v", out, err)
		}
	})
	t.Run("crashed", func(t *testing.T) {
		g := newGame(t)
		p := &fakeProvider{}
		p.set(stateOffline, 0)
		p.onPower = func(string) { g.up.Store(true); p.set(stateRunning, time.Second) }
		s := newService(t, g, p)
		s.append(live.Entry{Kind: live.KindError, Text: "last words"})
		s.append(live.Entry{Kind: live.KindLog, Text: "segfault"})
		var out lifecycleResult
		if err := call(t, s, "server.ensure_up", `{"timeoutSec":5}`, &out); err != nil {
			t.Fatal(err)
		}
		if out.Action != "started" || !strings.Contains(out.Cause, "crashed") || len(out.LastErrors) != 1 || out.LastLines[0] != "segfault" || strings.Join(p.signals, ",") != "start" {
			t.Fatalf("%+v %v", out, p.signals)
		}
	})
	t.Run("hung", func(t *testing.T) {
		g := newGame(t)
		p := &fakeProvider{}
		p.set(stateRunning, time.Hour)
		p.onPower = func(signal string) {
			if signal == "kill" {
				p.set(stateOffline, 0)
			} else {
				g.up.Store(true)
				p.set(stateRunning, time.Second)
			}
		}
		var out lifecycleResult
		if err := call(t, newService(t, g, p), "server.ensure_up", `{"timeoutSec":5}`, &out); err != nil {
			t.Fatal(err)
		}
		if out.Action != "restarted" || !strings.Contains(out.Cause, "hung") || strings.Join(p.signals, ",") != "kill,start" {
			t.Fatalf("%+v %v", out, p.signals)
		}
	})
	t.Run("still starting then answers", func(t *testing.T) {
		g := newGame(t)
		p := &fakeProvider{}
		p.set(stateStarting, 0)
		go func() { time.Sleep(40 * time.Millisecond); g.up.Store(true); p.set(stateRunning, time.Second) }()
		var out lifecycleResult
		if err := call(t, newService(t, g, p), "server.ensure_up", `{"timeoutSec":5}`, &out); err != nil || out.Action != "waited" || len(p.signals) != 0 {
			t.Fatalf("%+v %v %v", out, err, p.signals)
		}
	})
}

func TestWatcherRecordsTransitionsOnly(t *testing.T) {
	g := newGame(t)
	s := newService(t, g, nil)
	go s.watch(s.env.Context)
	states := func(text string) bool {
		_, err := s.env.Timeline.Wait(timeout(t), 0, func(e live.Entry) bool { return e.Kind == live.KindState && e.Text == text })
		return err == nil
	}
	if !states("down") {
		t.Fatal("initial down not recorded")
	}
	g.up.Store(true)
	if !states("up") {
		t.Fatal("up not recorded")
	}
	g.up.Store(false)
	cursor := s.env.Timeline.Cursor()
	time.Sleep(100 * time.Millisecond)
	found, _, _ := s.env.Timeline.Since(0, func(e live.Entry) bool { return e.Kind == live.KindState }, 0)
	if len(found) != 3 || found[2].Text != "down" || found[2].Source != live.SourceServer {
		t.Fatalf("states = %+v (cursor %d)", found, cursor)
	}
}

func TestStatusReportsGameEndpoint(t *testing.T) {
	g := newGame(t)
	g.up.Store(true)
	p := &fakeProvider{}
	p.set(stateRunning, 90*time.Second)
	var out statusResult
	if err := call(t, newService(t, g, p), "server.status", `{}`, &out); err != nil {
		t.Fatal(err)
	}
	if !out.Reachable || out.Hostname != "dev" || *out.Players != 2 || out.MaxPlayers != "48" || out.Process.UptimeSec != 90 || out.Provider != "fake" {
		t.Fatalf("status = %+v", out)
	}
	g.up.Store(false)
	if err := call(t, newService(t, g, nil), "server.status", `{}`, &out); err != nil || out.Reachable {
		t.Fatalf("down: %+v %v", out, err)
	}
}

func TestRegisterAddsEveryActionAndNeverFails(t *testing.T) {
	env := newEnv(t, live.ServerConfig{Address: "127.0.0.1:1"})
	if err := Register(env); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, a := range env.Registry.Actions() {
		names[a.Name] = true
	}
	for _, want := range []string{"server.status", "server.start", "server.stop", "server.restart", "server.kill", "server.command", "server.logs", "server.ensure_up"} {
		if !names[want] {
			t.Errorf("missing %s", want)
		}
	}
}

func TestStopNotConfirmedWhileTheServerStillAnswers(t *testing.T) {
	g := newGame(t)
	g.up.Store(true)
	p := &fakeProvider{}
	p.set(stateRunning, time.Hour)
	s := newService(t, g, p)
	_, err := s.run(context.Background(), "stop", 100*time.Millisecond)
	if code(err) != live.CodeTimeout {
		t.Fatalf("err = %v", err)
	}
}

type busyCompanion struct {
	fakeCompanion
	answer func(context.Context) error
}

func (c *busyCompanion) Server(ctx context.Context, _ string, _, _ any) error { return c.answer(ctx) }

func TestStartTellsWhetherScriptsRun(t *testing.T) {
	ready, silent := true, false
	for name, tt := range map[string]struct {
		answer func(context.Context) error
		want   *bool
	}{
		"ready":   {func(context.Context) error { return nil }, &ready},
		"loading": {func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }, &silent},
		"missing": {func(context.Context) error { return live.Errorf(live.CodeNotFound, "not running") }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGame(t)
			p := &fakeProvider{}
			p.set(stateOffline, 0)
			p.onPower = func(string) { g.up.Store(true); p.set(stateRunning, time.Second) }
			s := newService(t, g, p)
			s.env.Config.Companion.URL = "http://127.0.0.1:1/lugo_companion"
			s.env.Companion = &busyCompanion{answer: tt.answer}
			var out lifecycleResult
			if err := call(t, s, "server.start", `{"timeoutSec":1}`, &out); err != nil || !out.Done {
				t.Fatalf("%+v %v", out, err)
			}
			if (out.ScriptsReady == nil) != (tt.want == nil) || tt.want != nil && *out.ScriptsReady != *tt.want {
				t.Fatalf("ready = %v", out.ScriptsReady)
			}
		})
	}
}

// A server started by another Lugo session answers, but its console belongs to
// that session: commands go through the companion, or the error says why not.
func TestCommandReachesAServerThisSessionDidNotStart(t *testing.T) {
	g := newGame(t)
	g.up.Store(true)
	s := newService(t, g, newProcess(&live.ProcessConfig{}))
	err := call(t, s, "server.command", `{"command":"lugo_players","windowMs":0}`, nil)
	if e := live.AsError(err); e == nil || e.Code != live.CodeUnavailable || !strings.Contains(e.Message, "did not start it") || !strings.Contains(e.Hint, "server.ensure_up") {
		t.Fatalf("without companion: %v", err)
	}
	companion := &fakeCompanion{}
	s.env.Companion = companion
	var out commandResult
	if err := call(t, s, "server.command", `{"command":"lugo_players","windowMs":0}`, &out); err != nil || !out.Sent || companion.method != "server.command" {
		t.Fatalf("through the companion: %+v %v %+v", out, err, companion)
	}
	// Nothing answers: the server is really down, so start it first.
	g.up.Store(false)
	companion.method = ""
	if err := call(t, s, "server.command", `{"command":"status","windowMs":0}`, nil); !strings.Contains(fmtErr(err), "not running") || companion.method != "" {
		t.Fatalf("down: %v, companion %q", err, companion.method)
	}
}

func fmtErr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
