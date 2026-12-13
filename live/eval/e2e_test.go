package eval

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/companion"
	"github.com/FRFlo/lugo/live/companion/companiontest"
)

// The Go actions against the real Lua companion, over real HTTP and the fake
// FiveM runtime: protocol, engine delivery and the helpers end to end.
func TestAgainstTheLuaCompanion(t *testing.T) {
	lua := companiontest.NewLuaServer(t, `
		w.convars.lugo_token = string.rep('t', 40)
		w:startCompanion{ players = { { id = 1, identifiers = { 'license:abc' } } } }
		local garage = w:server('garage', Mock.resource(TMP_DIR, 'garage', {
			['fxmanifest.lua'] = "shared_script '@lugo_companion/trace.lua'\nserver_script 'main.lua'\n",
			['main.lua'] = "Garage = {}\nlocal spawned = 0\nfunction Garage.spawn(model) spawned = spawned + 1; return spawned, model end\n",
		}))
		garage:start()
		w:advance(300)
	`)
	server := httptest.NewServer(lua)
	t.Cleanup(server.Close)
	// Virtual time only moves when asked: keep it moving while calls wait.
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				lua.Advance(10 * time.Millisecond)
				time.Sleep(time.Millisecond)
			}
		}
	}()
	t.Cleanup(func() { close(stop); <-done })

	t.Setenv("LUGO_EVAL_TOKEN", strings.Repeat("t", 40))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	timeline := live.NewTimeline()
	env := &live.Env{
		Config: &live.Config{
			Environment: "development",
			Companion:   live.CompanionConfig{URL: server.URL + "/lugo_companion", Token: live.Secret{Env: "LUGO_EVAL_TOKEN"}},
			Clients:     []live.ClientConfig{{Name: "tester", Identifier: "license:abc"}},
		},
		Registry: live.NewRegistry(live.LimitsConfig{MaxActions: 1000, MaxRestarts: 10, MaxMinutes: 60, ActionTimeoutSec: 60}, timeline),
		Timeline: timeline, Workspace: workspace{root: t.TempDir()}, Context: ctx,
	}
	env.Companion = companion.New(env)
	if err := Register(env); err != nil {
		t.Fatal(err)
	}
	do := func(action string, args any, out any) {
		t.Helper()
		if err := env.CallAs(ctx, action, args, out); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	type result struct {
		OK     bool
		Values []any
		Output string
		Error  *ScriptError
	}

	var r result
	do("eval.lua", map[string]any{"code": "print('hello'); return 1 + 2, nil, 'x'"}, &r)
	if !r.OK || len(r.Values) != 3 || r.Values[0] != float64(3) || r.Output != "hello" {
		t.Fatalf("server eval = %+v", r)
	}
	do("eval.lua", map[string]any{"code": "return IsDuplicityVersion()", "side": "client"}, &r)
	if !r.OK || len(r.Values) != 1 || r.Values[0] != false {
		t.Fatalf("client eval = %+v", r)
	}
	do("eval.lua", map[string]any{"code": "local x = nil\nreturn x.y"}, &r)
	if r.OK || r.Error == nil || r.Error.Line != 2 || r.Error.Kind != "runtime" {
		t.Fatalf("error eval = %+v %+v", r, r.Error)
	}
	do("eval.lua", map[string]any{"code": "Wait(100) return 'late'", "resource": "garage"}, &r)
	if !r.OK || r.Values[0] != "late" {
		t.Fatalf("garage eval = %+v %+v", r, r.Error)
	}

	var probe, patch, inspect map[string]any
	do("eval.probe", map[string]any{"resource": "garage", "path": "Garage.spawn", "maxHits": 2}, &probe)
	do("eval.lua", map[string]any{"code": "return Garage.spawn('adder')", "resource": "garage"}, &r)
	if len(r.Values) != 2 || r.Values[0] != float64(1) {
		t.Fatalf("probed call = %+v", r)
	}
	var probes struct{ Probes []struct{ Hits int } }
	do("eval.probes", map[string]any{"resource": "garage"}, &probes)
	if len(probes.Probes) != 1 || probes.Probes[0].Hits != 1 {
		t.Fatalf("probes = %+v", probes)
	}
	do("eval.unprobe", map[string]any{"resource": "garage", "path": "Garage.spawn"}, &probe)
	if probe["restored"] != true {
		t.Fatalf("unprobe = %v", probe)
	}
	do("eval.patch", map[string]any{"resource": "garage", "path": "Garage.spawn", "source": "function(model) spawned = spawned + 10; return spawned, 'patched ' .. model end"}, &patch)
	if joined, _ := patch["joined"].([]any); len(joined) != 1 || joined[0] != "spawned" {
		t.Fatalf("patch = %v", patch)
	}
	do("eval.lua", map[string]any{"code": "return Garage.spawn('adder')", "resource": "garage"}, &r)
	if r.Values[0] != float64(11) || r.Values[1] != "patched adder" {
		t.Fatalf("patched call = %+v", r)
	}
	do("eval.inspect", map[string]any{"resource": "garage", "path": "Garage.spawn"}, &inspect)
	if inspect["kind"] != "lua" {
		t.Fatalf("inspect = %v", inspect)
	}
	do("eval.unpatch", map[string]any{"resource": "garage", "path": "Garage.spawn"}, &patch)
	if patch["restored"] != true {
		t.Fatalf("unpatch = %v", patch)
	}

	err := env.CallAs(ctx, "eval.lua", map[string]any{"code": "1", "resource": "unknown"}, nil)
	if live.AsError(err).Code != live.CodeNotFound {
		t.Fatalf("an unknown resource gives %v", err)
	}
}
