package features

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/companion/companiontest"
)

type stackWorkspace struct {
	noWorkspace
	root string
}

func (w stackWorkspace) Root() string { return w.root }
func (w stackWorkspace) Resources() []live.Resource {
	return []live.Resource{{Name: "garage", Path: "garage"}}
}
func (w stackWorkspace) ResourceOf(path string) string {
	resource, _, _ := strings.Cut(path, "/")
	return resource
}
func (w stackWorkspace) Resolve(path string) string { return strings.TrimPrefix(path, "@") }

// TestAgentLoop plays what an agent does, with every feature registered and the
// real Lua companion: trigger as the player, observe the server, assert its
// state, change the running code, replay, then restart through change.verify.
func TestAgentLoop(t *testing.T) {
	lua := companiontest.NewLuaServer(t, `
		w.convars.lugo_token = string.rep('t', 40)
		w:startCompanion{ players = { { id = 1, identifiers = { 'license:1' } } } }
		local garage = w:server('garage', Mock.resource(TMP_DIR, 'garage', {
			['fxmanifest.lua'] = "shared_script '@lugo_companion/trace.lua'\nserver_script 'main.lua'\n",
			['main.lua'] = "Garage = { out = {} }\nfunction Garage.price(model) return 10 end\nRegisterNetEvent('garage:spawn')\nAddEventHandler('garage:spawn', function(model)\n  if type(model) ~= 'string' then error('bad model') end\n  Garage.out[#Garage.out + 1] = { owner = source, model = model, price = Garage.price(model) }\nend)\n",
		}))
		w:manage(garage)
		garage:start()
		w:advance(300)
	`)
	server := httptest.NewServer(lua)
	t.Cleanup(server.Close)
	stop, done := make(chan struct{}), make(chan struct{})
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

	t.Setenv("LUGO_FEATURES_TEST_TOKEN", strings.Repeat("t", 40))
	config := testConfig(t)
	config.Companion.URL = server.URL + "/lugo_companion"
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	env, err := Start(ctx, config, stackWorkspace{root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	run := func(steps string) map[string]any {
		t.Helper()
		result, err := env.Registry.Call(ctx, "scenario.run", json.RawMessage(`{"scenario":{"name":"garage","resources":["garage"],"steps":`+steps+`}}`))
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(result)
		var out map[string]any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	const spawn = `{"name":"spawn as the player","do":"event.trigger","with":{"direction":"client_to_server","name":"garage:spawn","args":["adder"]},
		"waitFor":{"source":"server","kind":"event","name":"garage:spawn","resource":"garage","withinSec":10}}`
	check := func(expression, op, value string) string {
		return `{"do":"eval.lua","with":{"resource":"garage","code":"` + expression + `"},"expect":[{"path":"values[0]","op":"` + op + `","value":` + value + `}]}`
	}

	if out := run(`[` + spawn + `,` + check("Garage.out[1].owner", "equals", "1") + `,` + check("Garage.out[1].price", "equals", "10") + `]`); out["verdict"] != "passed" {
		t.Fatalf("scenario = %v", out)
	}
	patch := `{"do":"eval.patch","with":{"resource":"garage","path":"Garage.price","source":"function(model) return 99 end"}}`
	if out := run(`[` + patch + `,` + spawn + `,` + check("Garage.out[2].price", "equals", "99") + `]`); out["verdict"] != "passed" {
		t.Fatalf("after the hot patch = %v", out)
	}
	if out := run(`[` + check("Garage.price('x')", "equals", "10") + `]`); out["verdict"] == "passed" {
		t.Fatal("a wrong expectation passed")
	}

	var verdict map[string]any
	if err := env.CallAs(ctx, "change.verify", map[string]any{"paths": []string{"garage/main.lua"}}, &verdict); err != nil {
		t.Fatalf("change.verify: %v", err)
	}
	if out := run(`[` + check("#Garage.out", "equals", "0") + `,` + check("Garage.price('x')", "equals", "10") + `]`); out["verdict"] != "passed" {
		t.Fatalf("the restart did not reload the resource: %v after %v", out, verdict)
	}
}
