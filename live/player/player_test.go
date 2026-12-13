package player

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

type call struct {
	client, method string
	params         json.RawMessage
}

// fakeCaller records calls and answers with a canned JSON document.
type fakeCaller struct {
	calls  []call
	answer string
	err    error
}

func (f *fakeCaller) record(client, method string, params, out any) error {
	data, _ := json.Marshal(params)
	f.calls = append(f.calls, call{client, method, data})
	if f.err != nil {
		return f.err
	}
	if out == nil || f.answer == "" {
		return nil
	}
	return json.Unmarshal([]byte(f.answer), out)
}

func (f *fakeCaller) Server(_ context.Context, method string, params, out any) error {
	return f.record("", method, params, out)
}

func (f *fakeCaller) Client(_ context.Context, client, method string, params, out any) error {
	return f.record(client, method, params, out)
}

func newEnv(t *testing.T, caller live.Caller) *live.Env {
	t.Helper()
	config, err := live.ParseConfig([]byte(`{"environment":"development","clients":[{"name":"me","identifier":"license:abc"},{"name":"other","identifier":"license:def"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	timeline := live.NewTimeline()
	env := &live.Env{Config: config, Timeline: timeline, Companion: caller, Registry: live.NewRegistry(config.Limits, timeline), Context: context.Background()}
	if err := Register(env); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestActionsAreDescribedAndBounded(t *testing.T) {
	env := newEnv(t, &fakeCaller{})
	actions := env.Registry.Actions()
	if len(actions) != 15 {
		t.Fatalf("%d actions registered", len(actions))
	}
	catalogs := map[string]map[string]string{}
	for _, locale := range []string{"en", "fr"} {
		data, err := os.ReadFile("../../localization/live_player." + locale + ".json")
		if err != nil {
			t.Fatal(err)
		}
		messages := map[string]string{}
		if err := json.Unmarshal(data, &messages); err != nil {
			t.Fatal(err)
		}
		catalogs[locale] = messages
	}
	for _, action := range actions {
		var input struct {
			Type                 string                     `json:"type"`
			AdditionalProperties bool                       `json:"additionalProperties"`
			Properties           map[string]json.RawMessage `json:"properties"`
			Required             []string                   `json:"required"`
		}
		decoder := json.NewDecoder(bytes.NewReader(action.Input))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || input.Type != "object" || input.AdditionalProperties {
			t.Errorf("%s: bad schema %s (%v)", action.Name, action.Input, err)
		}
		for property, raw := range input.Properties {
			if !strings.HasPrefix(string(raw), "{") {
				t.Errorf("%s.%s: property is not a schema: %s", action.Name, property, raw)
			}
		}
		for _, locale := range []string{"en", "fr"} {
			if len(catalogs[locale]["live.action."+action.Name]) < 40 {
				t.Errorf("%s: missing or short %s description", action.Name, locale)
			}
		}
		if action.Timeout <= 0 || action.Timeout > 120*time.Second {
			t.Errorf("%s: timeout %v must be set and below the companion client limit", action.Name, action.Timeout)
		}
		mutates := map[string]bool{"player.teleport": true, "player.move": true, "player.look": true, "player.vehicle": true, "player.interact": true, "player.health": true, "player.bucket": true, "world.spawn_ped": true, "world.cleanup": true, "world.set": true}
		if action.ReadOnly == mutates[action.Name] {
			t.Errorf("%s: wrong read only flag", action.Name)
		}
	}
	if len(catalogs["en"]) != 15 || len(catalogs["fr"]) != 15 {
		t.Errorf("catalogs have %d and %d messages", len(catalogs["en"]), len(catalogs["fr"]))
	}
}

func TestArgumentsAreValidatedBeforeAnyCall(t *testing.T) {
	caller := &fakeCaller{}
	env := newEnv(t, caller)
	for name, tc := range map[string]struct{ action, args string }{
		"missing y":         {"player.teleport", `{"x":1}`},
		"out of the map":    {"player.teleport", `{"x":100000,"y":1}`},
		"huge z":            {"player.teleport", `{"x":1,"y":1,"z":99999}`},
		"overflow":          {"player.teleport", `{"x":1e999,"y":1}`},
		"unknown field":     {"player.teleport", `{"x":1,"y":1,"fast":true}`},
		"timeout too long":  {"player.teleport", `{"x":1,"y":1,"timeoutMs":600000}`},
		"unknown mode":      {"player.move", `{"x":1,"y":1,"mode":"fly"}`},
		"speed":             {"player.move", `{"x":1,"y":1,"speed":500}`},
		"look nothing":      {"player.look", `{}`},
		"look both":         {"player.look", `{"heading":1,"x":1,"y":1}`},
		"look pitch coords": {"player.look", `{"x":1,"y":1,"pitch":5}`},
		"spawn no model":    {"player.vehicle", `{"action":"spawn"}`},
		"model injection":   {"world.spawn_ped", `{"model":"a b; drop"}`},
		"seat on leave":     {"player.vehicle", `{"action":"leave","seat":0}`},
		"no control":        {"player.interact", `{}`},
		"control type":      {"player.interact", `{"control":true}`},
		"control index":     {"player.interact", `{"control":1000}`},
		"fraction control":  {"player.interact", `{"control":2.5}`},
		"duration":          {"player.interact", `{"control":"E","durationMs":600000}`},
		"amount on kill":    {"player.health", `{"action":"kill","amount":5}`},
		"armour":            {"player.health", `{"action":"armour","amount":500}`},
		"bucket":            {"player.bucket", `{"bucket":-1}`},
		"entity limit":      {"world.entities", `{"limit":100000}`},
		"entity type":       {"world.entities", `{"types":["boat"]}`},
		"z without xy":      {"world.entities", `{"z":4}`},
		"screen empty":      {"world.screen", `{}`},
		"screen mixed":      {"world.screen", `{"x":1,"y":1,"z":1,"screenX":0.5,"screenY":0.5}`},
		"screen range":      {"world.screen", `{"screenX":2,"screenY":0.5}`},
		"prompts radius":    {"world.prompts", `{"radius":-4}`},
		"look_at distance":  {"world.look_at", `{"distance":1e6}`},
		"weather":           {"world.set", `{"weather":"LAVA"}`},
		"set nothing":       {"world.set", `{}`},
		"minute alone":      {"world.set", `{"minute":5}`},
		"release with hour": {"world.set", `{"release":true,"hour":5}`},
		"hour":              {"world.set", `{"hour":24}`},
	} {
		_, err := env.Registry.Call(context.Background(), tc.action, json.RawMessage(tc.args))
		if got := live.AsError(err); got == nil || got.Code != live.CodeInvalid {
			t.Errorf("%s: error = %v, want invalid_argument", name, err)
		}
	}
	if len(caller.calls) != 0 {
		t.Fatalf("invalid arguments reached the companion: %+v", caller.calls)
	}
}

func TestClientCallCarriesParamsWithoutClient(t *testing.T) {
	caller := &fakeCaller{answer: `{"confirmed":true,"position":{"x":1.5,"y":2,"z":3},"heading":90,"distance":0.2,"groundZ":30.5,"withVehicle":false}`}
	env := newEnv(t, caller)
	result, err := env.Registry.Call(context.Background(), "player.teleport", json.RawMessage(`{"client":"other","x":1.5,"y":2,"heading":90}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.calls) != 1 || caller.calls[0].client != "other" || caller.calls[0].method != "player.teleport" {
		t.Fatalf("calls = %+v", caller.calls)
	}
	if got := string(caller.calls[0].params); got != `{"x":1.5,"y":2,"heading":90}` {
		t.Fatalf("params = %s", got)
	}
	typed, ok := result.(*teleportResult)
	if !ok || !typed.Confirmed || typed.Position.X != 1.5 || typed.GroundZ == nil || *typed.GroundZ != 30.5 {
		t.Fatalf("result = %#v", result)
	}
	entries, _, _ := env.Timeline.Since(0, func(e live.Entry) bool { return e.Name == "player.teleport" && e.Kind == live.KindState }, 10)
	if len(entries) != 1 || entries[0].Client != "other" || entries[0].Source != live.SourceClient {
		t.Fatalf("timeline = %+v", entries)
	}
}

func TestDefaultClientAndUnknownClient(t *testing.T) {
	caller := &fakeCaller{answer: `{"count":0,"truncated":false,"entities":[]}`}
	env := newEnv(t, caller)
	if _, err := env.Registry.Call(context.Background(), "world.entities", nil); err != nil {
		t.Fatal(err)
	}
	if caller.calls[0].client != "me" || string(caller.calls[0].params) != `{}` {
		t.Fatalf("call = %+v", caller.calls[0])
	}
	if entries, _, _ := env.Timeline.Since(0, func(e live.Entry) bool { return e.Kind == live.KindState }, 10); len(entries) != 0 {
		t.Fatalf("a read only action was recorded: %+v", entries)
	}
	_, err := env.Registry.Call(context.Background(), "world.entities", json.RawMessage(`{"client":"nobody"}`))
	if got := live.AsError(err); got.Code != live.CodeNotAllowed || len(caller.calls) != 1 {
		t.Fatalf("error = %v, calls = %d", err, len(caller.calls))
	}
}

func TestCompanionFailuresKeepTheirCode(t *testing.T) {
	caller := &fakeCaller{err: live.Errorf(live.CodeUnavailable, "the client is not connected")}
	env := newEnv(t, caller)
	_, err := env.Registry.Call(context.Background(), "player.state", nil)
	if got := live.AsError(err); got.Code != live.CodeUnavailable {
		t.Fatalf("error = %v", err)
	}
	caller.err = errors.New("boom")
	if _, err := env.Registry.Call(context.Background(), "player.health", json.RawMessage(`{"action":"kill"}`)); live.AsError(err).Code != live.CodeFailed {
		t.Fatalf("error = %v", err)
	}
	if entries, _, _ := env.Timeline.Since(0, func(e live.Entry) bool { return e.Kind == live.KindState }, 10); len(entries) != 0 {
		t.Fatalf("a failure was recorded as a state: %+v", entries)
	}
}

func TestBucketRunsOnTheServerForTheDeclaredIdentifier(t *testing.T) {
	caller := &fakeCaller{answer: `{"confirmed":true,"before":0,"bucket":5,"vehicleMoved":true}`}
	env := newEnv(t, caller)
	result, err := env.Registry.Call(context.Background(), "player.bucket", json.RawMessage(`{"client":"other","bucket":5}`))
	if err != nil {
		t.Fatal(err)
	}
	if c := caller.calls[0]; c.client != "" || c.method != "player.bucket" || string(c.params) != `{"identifier":"license:def","bucket":5}` {
		t.Fatalf("call = %+v", c)
	}
	if typed := result.(*bucketResult); !typed.Confirmed || typed.Bucket != 5 || !typed.VehicleMoved {
		t.Fatalf("result = %+v", typed)
	}
}
