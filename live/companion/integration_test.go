package companion

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/companion/companiontest"
)

const worldSetup = `
w.convars.lugo_token = '` + testToken + `'
local dir = Mock.resource(TMP_DIR, 'garage', {
  ['fxmanifest.lua'] = "version '3'\nserver_script 'server.lua'\nclient_script 'client.lua'\n",
  ['server.lua'] = [[
    RegisterNetEvent('garage:ping', function(x) TriggerClientEvent('garage:pong', source, x) end)
    exports('double', function(n) return n * 2 end)
  ]],
  ['client.lua'] = "RegisterNetEvent('garage:pong', function() end)\nexports('where', function() return 'client' end)",
})
server, clients = w:startCompanion{ players = { { id = 1, identifiers = { 'license:abc' } } } }
garage = w:server('garage', dir); w:manage(garage)
garageClient = w:client(1, 'garage', dir)
garage:start(); garageClient:start()
`

// luaWorld serves the real Lua companion over HTTP and pumps its virtual clock.
func luaWorld(t *testing.T) (*companiontest.LuaServer, *live.Env) {
	t.Helper()
	lua := companiontest.NewLuaServer(t, worldSetup)
	ts := httptest.NewServer(lua)
	t.Cleanup(ts.Close)
	env := newEnv(t, ts.URL+"/lugo_companion")
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				lua.Advance(20 * time.Millisecond)
			}
		}
	}()
	t.Cleanup(func() { close(stop); wg.Wait() })
	return lua, env
}

func timelineHas(env *live.Env, match live.Match) func() bool {
	predicate, _ := match.Compile()
	return func() bool {
		found, _, _ := env.Timeline.Since(0, predicate, 1)
		return len(found) > 0
	}
}

func TestEndToEndAgainstLua(t *testing.T) {
	lua, env := luaWorld(t)
	if err := Register(env); err != nil {
		t.Fatal(err)
	}

	t.Run("status", func(t *testing.T) {
		out := mustCall(t, env, "companion.status", map[string]any{})
		if out["reachable"] != true || out["outdated"] != false {
			t.Fatalf("%v", out)
		}
		client := out["clients"].([]any)[0].(map[string]any)
		if client["name"] != "alice" || client["connected"] != true {
			t.Fatalf("%v", out["clients"])
		}
	})

	t.Run("resources", func(t *testing.T) {
		out := mustCall(t, env, "resource.list", map[string]any{"contains": "garage"})
		if list := out["resources"].([]any); len(list) != 1 || list[0].(map[string]any)["version"] != "3" {
			t.Fatalf("%v", out)
		}
		out = mustCall(t, env, "resource.restart", map[string]any{"name": "garage"})
		if out["confirmed"] != true || out["state"] != "started" {
			t.Fatalf("%v", out)
		}
		_, err := call(t, env, "resource.stop", map[string]any{"name": "lugo_companion"})
		wantCode(t, err, live.CodeNotAllowed)
		_, err = call(t, env, "resource.start", map[string]any{"name": "missing"})
		wantCode(t, err, live.CodeNotFound)
	})

	t.Run("poller feeds the timeline", func(t *testing.T) {
		lua.Eval(`server.env.Lugo.record({kind='error', resource='garage', text='boom', file='garage/server/main.lua', line=3, data={a=1}}) return ''`)
		waitFor(t, "the error entry", timelineHas(env, live.Match{Kind: live.KindError, Resource: "garage"}))
		found, _, _ := env.Timeline.Since(0, func(e live.Entry) bool { return e.Kind == live.KindError }, 1)
		if e := found[0]; e.File != "resources/garage/server/main.lua" || e.Line != 3 || e.Source != live.SourceServer || string(e.Data) != `{"a":1}` {
			t.Fatalf("%+v", e)
		}
	})

	t.Run("trigger waits for a reply seen on the client", func(t *testing.T) {
		out := mustCall(t, env, "event.trigger", map[string]any{
			"direction": "client_to_server", "name": "garage:ping", "args": []any{"hello", nil, 3},
			"waitFor": "garage:pong", "timeoutMs": 10000,
		})
		if out["triggered"] != true || out["replied"] != true {
			t.Fatalf("%v", out)
		}
		reply := out["reply"].(map[string]any)
		if reply["source"] != "client" || reply["client"] != "alice" {
			t.Fatalf("%v", reply)
		}
		data := reply["data"].(map[string]any)
		if data["args"].([]any)[0] != "hello" {
			t.Fatalf("%v", data)
		}
	})

	t.Run("trigger without a reply times out honestly", func(t *testing.T) {
		_, err := call(t, env, "event.trigger", map[string]any{"direction": "server", "name": "garage:nothing", "waitFor": "garage:never", "timeoutMs": 300})
		wantCode(t, err, live.CodeTimeout)
	})

	t.Run("listen from the index", func(t *testing.T) {
		env.Workspace = fakeWorkspace{root: t.TempDir(), symbols: []live.Symbol{
			{Kind: "event", Name: "garage:a", Resource: "garage"}, {Kind: "export", Name: "x", Resource: "garage"}, {Kind: "event", Name: "other:b", Resource: "other"},
		}}
		out := mustCall(t, env, "event.listen", map[string]any{"resource": "garage", "side": "server", "ttlSec": 30})
		names := out["names"].([]any)
		if len(names) != 1 || names[0] != "garage:a" {
			t.Fatalf("%v", out)
		}
		lua.Eval(`garage.env.TriggerEvent('garage:a', 'x') return ''`)
		waitFor(t, "the listened event", timelineHas(env, live.Match{Kind: live.KindEvent, Name: "garage:a"}))
		_, err := call(t, env, "event.listen", map[string]any{})
		wantCode(t, err, live.CodeInvalid)
	})

	t.Run("exports and commands", func(t *testing.T) {
		out := mustCall(t, env, "export.call", map[string]any{"resource": "garage", "export": "double", "args": []any{4}})
		if out["values"].([]any)[0] != float64(8) {
			t.Fatalf("%v", out)
		}
		out = mustCall(t, env, "export.call", map[string]any{"resource": "garage", "export": "where", "side": "client"})
		if out["values"].([]any)[0] != "client" {
			t.Fatalf("%v", out)
		}
		_, err := call(t, env, "export.call", map[string]any{"resource": "garage", "export": "nope"})
		wantCode(t, err, live.CodeNotFound)
		out = mustCall(t, env, "command.run", map[string]any{"command": "help"})
		if out["submitted"] != true || out["confirmed"] != false {
			t.Fatalf("%v", out)
		}
		if got := lua.Eval(`return w.commandLog[#w.commandLog]`); got != "help" {
			t.Fatalf("command log %q", got)
		}
	})

	t.Run("trace status", func(t *testing.T) {
		out := mustCall(t, env, "event.trace_status", map[string]any{})
		if out["server"] == nil || out["client"] == nil {
			t.Fatalf("%v", out)
		}
	})

	t.Run("restarting the companion is confirmed by its new boot", func(t *testing.T) {
		before := mustCall(t, env, "companion.status", map[string]any{})["boot"]
		out := mustCall(t, env, "resource.restart", map[string]any{"name": "lugo_companion"})
		if out["confirmed"] != true || out["boot"] == before {
			t.Fatalf("%v (before %v)", out, before)
		}
		waitFor(t, "the restart to reach the timeline", timelineHas(env, live.Match{Kind: live.KindState, Contains: "restarted"}))
	})
}

func TestWrongTokenAgainstLua(t *testing.T) {
	lua := companiontest.NewLuaServer(t, worldSetup)
	ts := httptest.NewServer(lua)
	defer ts.Close()
	env := newEnv(t, ts.URL+"/lugo_companion")
	t.Setenv("LUGO_TEST_TOKEN", strings.Repeat("w", 40))
	env.Companion = New(env)
	e := wantCode(t, env.Companion.Server(t.Context(), "companion.status", nil, nil), live.CodeNotAllowed)
	if strings.Contains(e.Error(), strings.Repeat("w", 40)) {
		t.Fatal("token leaked")
	}
	var missing json.RawMessage
	// A resource that is not started answers with the server's own 404.
	absent := httptest.NewServer(http404{})
	defer absent.Close()
	env2 := newEnv(t, absent.URL+"/lugo_companion")
	wantCode(t, env2.Companion.Server(t.Context(), "companion.status", nil, &missing), live.CodeNotFound)
}
