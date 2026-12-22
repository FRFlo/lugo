package scenario

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/FRFlo/lugo/live"
)

func changeEnv(t *testing.T) *testEnv {
	e := newTestEnv(t)
	e.ws.resources = []live.Resource{
		{Name: "core"},
		{Name: "garage", Dependencies: []string{"core", "/server"}},
		{Name: "hud", Dependencies: []string{"garage"}},
		{Name: "dash", Dependencies: []string{"hud"}},
		{Name: "logger"},
		{Name: "lonely"},
		{Name: "ping", Dependencies: []string{"pong"}},
		{Name: "pong", Dependencies: []string{"ping"}},
	}
	e.ws.owners = map[string]string{"core/": "core", "garage/": "garage", "hud/": "hud", "dash/": "dash", "logger/": "logger", "lonely/": "lonely", "ping/": "ping", "pong/": "pong"}
	e.ws.symbols = []live.Symbol{
		{Kind: "event", Name: "garage:enter", Resource: "garage", File: "garage/server.lua", Line: 3},
		{Kind: "event", Name: "garage:enter", Resource: "logger", File: "logger/main.lua", Line: 9},
		{Kind: "export", Name: "getPlate", Resource: "garage", File: "garage/exports.lua"},
		{Kind: "export", Name: "getPlate", Resource: "dash", File: "dash/main.lua"},
		{Kind: "event", Name: "unrelated", Resource: "lonely", File: "lonely/main.lua"},
	}
	for _, file := range []string{"garage/server.lua", "garage/exports.lua", "hud/client.lua", "hud/b.lua", "lonely/main.lua", "core/a.lua", "ping/x.lua", "garage/fxmanifest.lua"} {
		writeFile(t, e.ws.root, file, "-- "+file)
	}
	return e
}

func names(impacts []Impact) []string {
	var out []string
	for _, i := range impacts {
		out = append(out, i.Name)
	}
	return out
}

func plan(t *testing.T, e *testEnv, paths ...string) *Plan {
	t.Helper()
	result, err := e.call(t, "change.plan", map[string]any{"paths": paths})
	if err != nil {
		t.Fatal(err)
	}
	return result.(*Plan)
}

func TestPlanFollowsManifestsEventsAndExports(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	got := plan(t, e, "garage/server.lua")
	if !reflect.DeepEqual(names(got.Touched), []string{"garage"}) {
		t.Fatalf("%+v", got.Touched)
	}
	// hud and dash through the manifests, logger through the event it handles.
	if !reflect.DeepEqual(names(got.Dependents), []string{"dash", "hud", "logger"}) {
		t.Fatalf("%+v", got.Dependents)
	}
	if !reflect.DeepEqual(got.RestartOrder, []string{"garage", "hud", "logger", "dash"}) && !reflect.DeepEqual(got.RestartOrder, []string{"garage", "hud", "dash", "logger"}) {
		t.Fatalf("%v", got.RestartOrder)
	}
	for _, impact := range got.Dependents {
		if impact.Name == "logger" {
			mustContain(t, impact.Reasons[0], `event "garage:enter"`, "garage/server.lua")
		}
		if impact.Name == "dash" {
			mustContain(t, strings.Join(impact.Reasons, " "), "hud")
		}
	}
	if got.Refresh {
		t.Fatalf("an edited script needs no refresh: %s", got.RefreshReason)
	}
	// The export users are found from the file that defines it.
	got = plan(t, e, "garage/exports.lua")
	if !reflect.DeepEqual(names(got.Dependents), []string{"dash", "hud"}) {
		t.Fatalf("%+v", got.Dependents)
	}
	// A leaf change touches only itself.
	if got = plan(t, e, "lonely/main.lua"); len(got.Dependents) != 0 || !reflect.DeepEqual(got.RestartOrder, []string{"lonely"}) {
		t.Fatalf("%+v", got)
	}
}

func TestPlanRestartOrderPutsDependenciesFirst(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	got := plan(t, e, "core/a.lua", "hud/b.lua")
	want := []string{"core", "garage", "hud", "dash"}
	if !reflect.DeepEqual(got.RestartOrder, want) {
		t.Fatalf("%v want %v", got.RestartOrder, want)
	}
}

func TestPlanSurvivesDependencyCycles(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	got := plan(t, e, "ping/x.lua")
	if !reflect.DeepEqual(got.RestartOrder, []string{"ping", "pong"}) || len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "cycle") {
		t.Fatalf("%+v", got)
	}
}

func TestPlanDecidesRefresh(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	if got := plan(t, e, "garage/fxmanifest.lua"); !got.Refresh || !strings.Contains(got.RefreshReason, "manifest") {
		t.Fatalf("%+v", got)
	}
	// A path that no longer exists is a deleted file.
	if got := plan(t, e, "garage/removed.lua"); !got.Refresh {
		t.Fatalf("%+v", got)
	}
	if got := plan(t, e, "garage/server.lua"); got.Refresh {
		t.Fatalf("%+v", got)
	}
	if got := plan(t, e, "README.md"); len(got.RestartOrder) != 0 || !reflect.DeepEqual(got.Unmapped, []string{"README.md"}) {
		t.Fatalf("%+v", got)
	}
}

func TestPlanRejectsPathsOutsideTheWorkspace(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	for _, p := range []string{"../x", "/etc/passwd"} {
		if _, err := e.call(t, "change.plan", map[string]any{"paths": []string{p}}); code(err) != live.CodeInvalid {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestPlanDetectsChangesWithGit(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	e := changeEnv(t)
	repo := e.ws.root
	e.ws.root = filepath.Join(repo, "server-data") // the workspace is a subfolder of the repository
	writeFile(t, e.ws.root, "garage/server.lua", "one")
	writeFile(t, e.ws.root, "hud/client.lua", "one")
	writeFile(t, repo, "outside.txt", "x")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	writeFile(t, e.ws.root, "garage/server.lua", "two")
	writeFile(t, e.ws.root, "dash/new.lua", "new")
	writeFile(t, repo, "outside.txt", "changed")
	got := plan(t, e)
	if got.Source != "git" || !reflect.DeepEqual(got.Changed, []string{"dash/new.lua", "garage/server.lua"}) {
		t.Fatalf("%+v", got)
	}
	if !got.Refresh || !strings.Contains(got.RefreshReason, "dash/new.lua") {
		t.Fatalf("a new file needs a refresh: %+v", got)
	}
	if !strings.Contains(e.f.diffStat(), "garage/server.lua") {
		t.Fatalf("diff stat: %q", e.f.diffStat())
	}
}

func TestPlanWithoutGitNorPaths(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	got := plan(t, e)
	if got.Source != "none" || len(got.Warnings) == 0 || len(got.RestartOrder) != 0 {
		t.Fatalf("%+v", got)
	}
}

func saveScenario(t *testing.T, e *testEnv, body string) {
	t.Helper()
	var sc Scenario
	if err := json.Unmarshal([]byte(body), &sc); err != nil {
		t.Fatal(err)
	}
	if _, err := e.call(t, "scenario.save", map[string]any{"scenario": sc}); err != nil {
		t.Fatal(err)
	}
}

func TestPlanPicksRelevantScenarios(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	saveScenario(t, e, `{"name":"by-list","resources":["hud"],"steps":[{"do":"test.echo"}]}`)
	saveScenario(t, e, `{"name":"by-event","steps":[{"do":"test.fire","with":{"name":"garage:enter"}}]}`)
	saveScenario(t, e, `{"name":"by-wait","steps":[{"waitFor":{"name":"getPlate"}}]}`)
	saveScenario(t, e, `{"name":"by-resource","steps":[{"do":"test.echo","with":{"resource":"dash"}}]}`)
	saveScenario(t, e, `{"name":"unrelated","resources":["lonely"],"steps":[{"do":"test.echo","with":{"v":"hello"}}]}`)
	got := plan(t, e, "garage/server.lua")
	if !reflect.DeepEqual(names(got.Scenarios), []string{"by-event", "by-list", "by-resource", "by-wait"}) {
		t.Fatalf("%+v", got.Scenarios)
	}
	mustContain(t, strings.Join(got.Scenarios[0].Reasons, " "), "garage:enter")
}

func TestVerifyRefreshesRestartsInOrderAndRunsScenarios(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	var order []string
	e.env.Registry.Add(
		live.Action{Name: "resource.refresh", Input: schema(``), Run: func(context.Context, json.RawMessage) (any, error) {
			order = append(order, "refresh")
			return nil, nil
		}},
		live.Action{Name: "resource.restart", Restart: true, Input: schema(`"name":{}`), Run: func(_ context.Context, raw json.RawMessage) (any, error) {
			var in struct{ Name string }
			_ = json.Unmarshal(raw, &in)
			order = append(order, in.Name)
			return nil, nil
		}},
	)
	saveScenario(t, e, `{"name":"garage-check","resources":["garage"],"steps":[{"do":"test.echo","with":{"value":1}}]}`)
	writeFile(t, e.ws.root, "garage/fxmanifest.lua", "x")
	result, err := e.call(t, "change.verify", map[string]any{"paths": []string{"garage/fxmanifest.lua"}, "settleSec": 1})
	if err != nil {
		t.Fatal(err)
	}
	v := result.(*Verdict)
	if v.Verdict != Passed || !v.Refreshed {
		t.Fatalf("%+v", v)
	}
	if want := []string{"refresh", "garage", "hud", "dash"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("%v", order)
	}
	if len(v.Scenarios) != 1 || v.Scenarios[0].Verdict != Passed || v.Scenarios[0].Report == "" {
		t.Fatalf("%+v", v.Scenarios)
	}
	if e.env.Registry.Usage().Restarts != 4 {
		t.Fatalf("verify and its three restarts count against the limit: %+v", e.env.Registry.Usage())
	}
}

func TestVerifyFailsOnNewScriptErrors(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	e.env.Registry.Add(live.Action{Name: "resource.restart", Restart: true, Input: schema(`"name":{}`), Run: func(_ context.Context, raw json.RawMessage) (any, error) {
		var in struct{ Name string }
		_ = json.Unmarshal(raw, &in)
		if in.Name == "hud" {
			e.env.Timeline.Append(live.Entry{Kind: live.KindError, Resource: "hud", Text: "syntax error near end", File: "hud/client.lua", Line: 4})
		}
		return nil, nil
	}})
	saveScenario(t, e, `{"name":"never-runs","resources":["hud"],"steps":[{"do":"test.echo"}]}`)
	result, err := e.call(t, "change.verify", map[string]any{"paths": []string{"garage/server.lua"}, "settleSec": 1})
	if err != nil {
		t.Fatal(err)
	}
	v := result.(*Verdict)
	if v.Verdict != Failed || len(v.Errors) != 1 || len(v.Scenarios) != 0 {
		t.Fatalf("%+v", v)
	}
	mustContain(t, v.Reason, "hud", "hud/client.lua:4")
}

func TestVerifyFailureOfARestartOrAScenario(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	e.env.Registry.Add(live.Action{Name: "resource.restart", Restart: true, Input: schema(`"name":{}`), Run: func(_ context.Context, raw json.RawMessage) (any, error) {
		if strings.Contains(string(raw), "hud") {
			return nil, live.Errorf(live.CodeFailed, "could not start")
		}
		return nil, nil
	}})
	v, err := e.call(t, "change.verify", map[string]any{"paths": []string{"hud/client.lua"}, "settleSec": 1})
	if err != nil || v.(*Verdict).Verdict != Failed {
		t.Fatalf("%+v %v", v, err)
	}
	mustContain(t, v.(*Verdict).Reason, "restart of hud failed", "could not start")

	e = changeEnv(t)
	e.env.Registry.Add(live.Action{Name: "resource.restart", Restart: true, Input: schema(`"name":{}`), Run: func(context.Context, json.RawMessage) (any, error) { return nil, nil }})
	saveScenario(t, e, `{"name":"red","resources":["lonely"],"steps":[{"do":"test.error"}]}`)
	v, err = e.call(t, "change.verify", map[string]any{"paths": []string{"lonely/main.lua"}, "settleSec": 1})
	if err != nil || v.(*Verdict).Verdict != Failed || v.(*Verdict).Scenarios[0].Failure == nil {
		t.Fatalf("%+v %v", v, err)
	}
	v, err = e.call(t, "change.verify", map[string]any{"paths": []string{"lonely/main.lua"}, "settleSec": 1, "scenarios": false})
	if err != nil || v.(*Verdict).Verdict != Passed {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestVerifyWithNothingToDo(t *testing.T) {
	t.Parallel()
	e := changeEnv(t)
	v, err := e.call(t, "change.verify", map[string]any{"paths": []string{"README.md"}})
	if err != nil || v.(*Verdict).Verdict != "no_change" {
		t.Fatalf("%+v %v", v, err)
	}
}
