package quality

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

type abuseFixture struct {
	env       *live.Env
	companion *fakeCompanion
	abuse     *abuse
	mu        sync.Mutex
	triggered []map[string]any
	money     int
	steps     []string
	// onTrigger runs for every call of event.trigger.
	onTrigger func(f *abuseFixture, name string, args []any) error
}

func newAbuseFixture(t *testing.T) *abuseFixture {
	t.Helper()
	f := &abuseFixture{companion: &fakeCompanion{}, money: 100}
	f.env, _ = testEnv(t, f.companion)
	f.env.Workspace = fakeWorkspace{
		resources: []live.Resource{{Name: "garage"}, {Name: "shop"}},
		symbols: []live.Symbol{
			{Kind: "event", Name: "garage:buy", Direction: "host-to-lua", Profile: "server", Resource: "garage", File: "resources/garage/server/main.lua", Line: 10},
			{Kind: "event", Name: "garage:buy", Direction: "host-to-lua", Profile: "server", Resource: "garage", File: "resources/garage/server/other.lua", Line: 3},
			{Kind: "event", Name: "garage:sell", Direction: "host-to-lua", Profile: "server", Resource: "garage", File: "resources/garage/server/main.lua", Line: 40},
			{Kind: "event", Name: "shop:open", Direction: "host-to-lua", Profile: "server", Resource: "shop", File: "resources/shop/server/main.lua", Line: 5},
			{Kind: "event", Name: "garage:ui", Direction: "host-to-lua", Profile: "client", Resource: "garage"},
			{Kind: "event", Name: "garage:notify", Direction: "lua-to-host", Profile: "server", Resource: "garage"},
			{Kind: "event", Name: "txAdmin:events:x", Direction: "host-to-lua", Profile: "server", Resource: "garage"},
			{Kind: "event", Name: "lugo:call", Direction: "host-to-lua", Profile: "server", Resource: "garage"},
			{Kind: "event", Name: "vendor:evt", Direction: "host-to-lua", Profile: "server", Resource: "vendor"},
			{Kind: "export", Name: "garage:ex", Direction: "host-to-lua", Profile: "server", Resource: "garage"},
		},
	}
	addAction(f.env, "event.trigger", false, func(raw json.RawMessage) (any, error) {
		var call struct {
			Client    string
			Direction string
			Name      string
			Args      []any
		}
		if err := json.Unmarshal(raw, &call); err != nil {
			return nil, err
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.triggered = append(f.triggered, map[string]any{"client": call.Client, "direction": call.Direction, "name": call.Name, "args": call.Args})
		if f.onTrigger != nil {
			return map[string]any{}, f.onTrigger(f, call.Name, call.Args)
		}
		return map[string]any{}, nil
	})
	addAction(f.env, "framework.player", true, func(json.RawMessage) (any, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return map[string]any{"money": f.money, "name": "tester"}, nil
	})
	addAction(f.env, "player.teleport", false, func(raw json.RawMessage) (any, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.steps = append(f.steps, "teleport "+string(raw))
		return map[string]any{}, nil
	})
	f.abuse = newAbuse(f.env)
	f.abuse.sleep = noSleep
	f.env.Registry.Add(f.abuse.actions()...)
	return f
}

func (f *abuseFixture) call(action, args string) (map[string]any, error) {
	result, err := f.env.Registry.Call(context.Background(), action, json.RawMessage(args))
	if err != nil {
		return nil, err
	}
	data, _ := json.Marshal(result)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return out, nil
}

func results(out map[string]any) map[string]map[string]any {
	by := map[string]map[string]any{}
	for _, r := range out["results"].([]any) {
		m := r.(map[string]any)
		by[m["event"].(string)+"/"+m["id"].(string)] = m
	}
	return by
}

func TestPlanListsOnlyReachableWorkspaceEvents(t *testing.T) {
	f := newAbuseFixture(t)
	out, err := f.call("abuse.plan", `{"maxCases":200}`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range out["events"].([]any) {
		names = append(names, e.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "garage:buy,garage:sell,shop:open" {
		t.Errorf("events = %v", names)
	}
	if len(f.triggered) != 0 {
		t.Error("a plan must send nothing")
	}
}

func TestPlanRefusesForeignAndReservedEvents(t *testing.T) {
	f := newAbuseFixture(t)
	for _, args := range []string{
		`{"events":["txAdmin:events:x"]}`, `{"events":["lugo:call"]}`, `{"events":["vendor:evt"]}`,
		`{"events":["garage:notify"]}`, `{"events":["nope"]}`, `{"resource":"vendor"}`, `{"resource":"unknown"}`,
	} {
		for _, action := range []string{"abuse.plan", "abuse.run"} {
			_, err := f.call(action, args)
			if e := live.AsError(err); e == nil || e.Code != live.CodeNotAllowed {
				t.Errorf("%s %s: err = %v", action, args, err)
			}
		}
	}
	if len(f.triggered) != 0 {
		t.Errorf("nothing may be sent: %v", f.triggered)
	}
}

func TestGenerateCoversTheRequestedShapesWithinBounds(t *testing.T) {
	args := abuseArgs{ArgCount: 2, Burst: 7, StringLength: 5000, Depth: 10}
	byID := map[string]Case{}
	for _, c := range generate("e", args) {
		byID[c.ID] = c
	}
	for _, id := range []string{"no_args", "nil", "wrong_string", "wrong_number", "wrong_boolean", "wrong_table", "negative", "huge_number", "huge_integer", "fractional", "nan_string", "infinity_string", "long_string", "deep_table", "other_player_id", "foreign_net_id", "replay", "burst", "far_away", "without_job"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("case %s missing", id)
		}
	}
	if len(byID["negative"].Args) != 2 || byID["no_args"].Args == nil || len(byID["no_args"].Args) != 0 {
		t.Errorf("arguments: %v %v", byID["negative"].Args, byID["no_args"].Args)
	}
	if byID["burst"].Times != 7 || byID["replay"].Times != 2 {
		t.Error("times")
	}
	if s := byID["long_string"].Args[0].(string); len(s) != 5000 {
		t.Errorf("long string = %d", len(s))
	}
	depth := 0
	for v := byID["deep_table"].Args[0]; ; depth++ {
		m, ok := v.(map[string]any)
		if !ok {
			break
		}
		v = m["n"]
	}
	if depth != 10 {
		t.Errorf("depth = %d", depth)
	}
	for _, id := range []string{"other_player_id", "foreign_net_id", "far_away", "without_job"} {
		if byID[id].Skip == "" {
			t.Errorf("%s needs inputs it was not given", id)
		}
	}
}

func TestGenerateMutatesOnePositionOfLegitimateArgs(t *testing.T) {
	player := 7
	args := abuseArgs{ArgCount: 1, Burst: 3, StringLength: 10, Depth: 2, OtherPlayer: &player,
		Context: &AbuseContext{LegitimateArgs: []any{"car", 5}, Far: &Step{Action: "player.teleport"}}}
	byID := map[string]Case{}
	for _, c := range generate("e", args) {
		byID[c.ID] = c
	}
	c := byID["negative@2"]
	if len(c.Args) != 2 || c.Args[0] != "car" || c.Args[1] != -1 {
		t.Errorf("negative@2 = %v", c.Args)
	}
	if got := byID["other_player_id@1"].Args; got[0] != 7 || got[1] != 5 {
		t.Errorf("other_player_id@1 = %v", got)
	}
	if byID["far_away"].Skip != "" || byID["far_away"].Needs != "far" {
		t.Errorf("far_away = %+v", byID["far_away"])
	}
	if byID["without_job"].Skip == "" {
		t.Error("without_job has no step")
	}
	if len(byID["replay"].Args) != 2 {
		t.Errorf("replay = %v", byID["replay"].Args)
	}
}

func TestBoundsAreEnforced(t *testing.T) {
	f := newAbuseFixture(t)
	for _, args := range []string{`{"burst":51}`, `{"stringLength":60001}`, `{"depth":65}`, `{"maxCases":201}`, `{"gapMs":99}`, `{"argCount":5}`,
		`{"context":{"far":{"action":"server.restart"}}}`, `{"context":{"far":{"action":"abuse.run"}}}`} {
		if _, err := f.call("abuse.run", args); err == nil {
			t.Errorf("%s accepted", args)
		}
	}
	out, err := f.call("abuse.plan", `{"maxCases":5}`)
	if err != nil || out["cases"].(float64) != 5 {
		t.Errorf("cases = %v, %v", out, err)
	}
	if len(f.triggered) != 0 {
		t.Error("nothing may be sent")
	}
}

func TestRunClassifiesOutcomes(t *testing.T) {
	f := newAbuseFixture(t)
	f.onTrigger = func(f *abuseFixture, name string, args []any) error {
		switch {
		case len(args) == 0:
			f.env.Timeline.Append(live.Entry{Source: live.SourceServer, Kind: live.KindError, Resource: "garage", File: "resources/garage/server/main.lua", Line: 12, Text: "attempt to index a nil value"})
		case args[0] == -1.0:
			f.money -= 50
		case args[0] == "NaN":
			return live.Errorf(live.CodeUnavailable, "client is not connected")
		}
		return nil
	}
	out, err := f.call("abuse.run", `{"events":["garage:buy"],"cases":["no_args","negative","nan_string","wrong_string","fractional"],
	  "invariants":[{"name":"money","action":"framework.player","path":"money"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	by := results(out)
	expect := map[string]string{"no_args": outcomeScriptError, "negative": outcomeStateChanged, "nan_string": outcomeNotDelivered, "wrong_string": outcomeHandled, "fractional": outcomeHandled}
	for id, want := range expect {
		if got := by["garage:buy/"+id]["outcome"]; got != want {
			t.Errorf("%s = %v, want %s (%v)", id, got, want, by["garage:buy/"+id])
		}
	}
	e := by["garage:buy/no_args"]["errors"].([]any)[0].(map[string]any)
	if e["file"] != "resources/garage/server/main.lua" || e["line"].(float64) != 12 {
		t.Errorf("evidence = %v", e)
	}
	if obs := by["garage:buy/no_args"]["observation"].(string); !strings.HasPrefix(obs, "observed a script error at resources/garage/server/main.lua:12") {
		t.Errorf("observation = %q", obs)
	}
	change := by["garage:buy/negative"]["changes"].([]any)[0].(map[string]any)
	if change["before"] != "100" || change["after"] != "50" {
		t.Errorf("change = %v", change)
	}
	if !strings.Contains(by["garage:buy/wrong_string"]["observation"].(string), "does not show that the input was validated") {
		t.Error("a handled case must not claim safety")
	}
	for _, call := range f.triggered {
		if call["direction"] != "client_to_server" || call["client"] != "main" {
			t.Errorf("call = %v", call)
		}
	}
}

func TestRunStopsAtFirstOutage(t *testing.T) {
	f := newAbuseFixture(t)
	f.onTrigger = func(f *abuseFixture, name string, args []any) error {
		if len(args) == 1 && args[0] == -1.0 {
			f.companion.pingErr = errors.New("timeout")
		}
		return nil
	}
	out, err := f.call("abuse.run", `{"events":["garage:buy","shop:open"],"cases":["no_args","negative","fractional"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.triggered) != 2 {
		t.Errorf("sent %d calls after the outage began", len(f.triggered))
	}
	list := out["results"].([]any)
	last := list[len(list)-1].(map[string]any)
	if last["id"] != "negative" || last["outcome"] != outcomeUnresponsive {
		t.Errorf("last = %v", last)
	}
	if !strings.Contains(out["stopped"].(string), "stopped after garage:buy negative") {
		t.Errorf("stopped = %v", out["stopped"])
	}
}

func TestRunRefusesWhenServerAlreadyDown(t *testing.T) {
	f := newAbuseFixture(t)
	f.companion.pingErr = errors.New("down")
	_, err := f.call("abuse.run", `{"events":["garage:buy"]}`)
	if e := live.AsError(err); e == nil || e.Code != live.CodeUnavailable {
		t.Errorf("err = %v", err)
	}
	if len(f.triggered) != 0 {
		t.Error("nothing may be sent to a server that does not answer")
	}
}

func TestRunRefusesNonReadOnlyInvariant(t *testing.T) {
	f := newAbuseFixture(t)
	for _, inv := range []string{`{"name":"x","action":"player.teleport"}`, `{"name":"x","action":"nope.nope"}`, `{"name":"","action":"framework.player"}`} {
		_, err := f.call("abuse.run", `{"events":["garage:buy"],"invariants":[`+inv+`]}`)
		if err == nil {
			t.Errorf("%s accepted", inv)
		}
	}
	if len(f.triggered) != 0 {
		t.Error("nothing may be sent")
	}
}

func TestRunSituationalCasesRestoreTheTester(t *testing.T) {
	f := newAbuseFixture(t)
	out, err := f.call("abuse.run", `{"events":["garage:buy"],"cases":["far_away","without_job","replay","burst"],"burst":4,
	  "context":{"legitimateArgs":["car"],"far":{"action":"player.teleport","args":{"x":9999}},"restore":{"action":"player.teleport","args":{"x":0}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	by := results(out)
	if by["garage:buy/without_job"]["outcome"] != "skipped" {
		t.Errorf("without_job = %v", by["garage:buy/without_job"])
	}
	if got := strings.Join(f.steps, ";"); got != `teleport {"x":9999};teleport {"x":0}` {
		t.Errorf("steps = %s", got)
	}
	// far_away once, replay twice, burst four times.
	if len(f.triggered) != 1+2+4 {
		t.Errorf("triggered %d", len(f.triggered))
	}
}

func TestRunStopsWhenContextEnds(t *testing.T) {
	f := newAbuseFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.abuse.sleep = func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() }
	raw, _ := json.Marshal(map[string]any{"events": []string{"garage:buy"}})
	if _, err := f.abuse.run(ctx, raw); err == nil {
		t.Error("a cancelled run must fail")
	}
}
