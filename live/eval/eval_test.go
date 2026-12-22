package eval

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

type call struct {
	side, client, method string
	req                  request
}

// fakeCaller stands in for the companion: handler answers each call with a
// JSON result or an error.
type fakeCaller struct {
	mu      sync.Mutex
	calls   []call
	handler func(n int, c call) (string, error)
}

func (f *fakeCaller) answer(side, client, method string, params, out any) error {
	encoded, err := json.Marshal(params)
	if err != nil {
		return err
	}
	c := call{side: side, client: client, method: method}
	if err := json.Unmarshal(encoded, &c.req); err != nil {
		return err
	}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	n := len(f.calls)
	f.mu.Unlock()
	result, err := f.handler(n, c)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(result), out)
}

func (f *fakeCaller) Server(_ context.Context, method string, params, out any) error {
	return f.answer("server", "", method, params, out)
}

func (f *fakeCaller) Client(_ context.Context, client, method string, params, out any) error {
	return f.answer("client", client, method, params, out)
}

func (f *fakeCaller) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeCaller) last() call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

type workspace struct{ root string }

func (w workspace) Root() string               { return w.root }
func (w workspace) Resources() []live.Resource { return nil }
func (w workspace) Symbols() []live.Symbol     { return nil }
func (w workspace) ResourceOf(string) string   { return "" }
func (w workspace) Resolve(string) string      { return "" }

type fixture struct {
	env    *live.Env
	caller *fakeCaller
	cancel context.CancelFunc
}

func newFixture(t *testing.T, handler func(n int, c call) (string, error)) *fixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	timeline := live.NewTimeline()
	caller := &fakeCaller{handler: handler}
	env := &live.Env{
		Config:    &live.Config{Environment: "development", Clients: []live.ClientConfig{{Name: "tester", Identifier: "license:abc"}}},
		Registry:  live.NewRegistry(live.LimitsConfig{MaxActions: 1000, MaxRestarts: 10, MaxMinutes: 60, ActionTimeoutSec: 60}, timeline),
		Timeline:  timeline,
		Companion: caller,
		Workspace: workspace{root: t.TempDir()},
		Context:   ctx,
	}
	if err := Register(env); err != nil {
		t.Fatal(err)
	}
	return &fixture{env: env, caller: caller, cancel: cancel}
}

func (f *fixture) call(action, args string) (map[string]any, error) {
	result, err := f.env.Registry.Call(context.Background(), action, json.RawMessage(args))
	if err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(result)
	var out map[string]any
	_ = json.Unmarshal(encoded, &out)
	return out, nil
}

func (f *fixture) code(t *testing.T, action, args string) string {
	t.Helper()
	_, err := f.call(action, args)
	var failure *live.Error
	if !errors.As(err, &failure) {
		t.Fatalf("%s %s: want a live error, got %v", action, args, err)
	}
	return failure.Code
}

// withEngine answers engine_missing until the engine arrives, as a fresh companion does.
func withEngine(result string) func(int, call) (string, error) {
	return func(_ int, c call) (string, error) {
		if c.req.Engine == "" {
			return "", live.Errorf(live.CodeNotFound, "engine_missing")
		}
		return result, nil
	}
}

const okResult = `{"ok":true,"count":2,"values":[3,null],"output":"hi","durationMs":4}`

func TestEngineVersionMatchesLua(t *testing.T) {
	match := regexp.MustCompile(`version = (\d+),`).FindStringSubmatch(engineSource)
	if match == nil || match[1] != strconv.Itoa(engineVersion) {
		t.Fatalf("engineVersion %d does not match engine.lua (%v)", engineVersion, match)
	}
}

func TestEverySnippetIsEmbedded(t *testing.T) {
	for name, text := range map[string]string{"engine": engineSource, "probe": probeSource, "patch": patchSource, "inspect": inspectSource} {
		if !strings.Contains(text, "__lugo_eval") && name != "engine" {
			t.Errorf("%s does not use the engine", name)
		}
		if len(text) < 500 {
			t.Errorf("%s looks empty", name)
		}
	}
}

func TestLuaSendsTheEngineOnceItIsAskedFor(t *testing.T) {
	f := newFixture(t, withEngine(okResult))
	out, err := f.call("eval.lua", `{"code":"1 + 2","args":[1,null],"session":"s","timeoutMs":3000}`)
	if err != nil {
		t.Fatal(err)
	}
	if f.caller.count() != 2 {
		t.Fatalf("calls = %d, want the plain call and its retry with the engine", f.caller.count())
	}
	first, second := f.caller.calls[0], f.caller.calls[1]
	if first.req.Engine != "" || second.req.Engine != engineSource || second.req.Version != engineVersion {
		t.Fatalf("engine sent wrongly: first %d bytes, second %d bytes, version %d", len(first.req.Engine), len(second.req.Engine), second.req.Version)
	}
	r := second.req
	if r.Code != "1 + 2" || r.Resource != "lugo_companion" || r.Session != "s" || r.TimeoutMs != 3000 || len(r.Args) != 2 || string(r.Args[1]) != "null" || r.File {
		t.Fatalf("request = %+v", r)
	}
	if second.method != "eval.run" || second.side != "server" {
		t.Fatalf("routed to %s %s", second.side, second.method)
	}
	if out["ok"] != true || out["output"] != "hi" || out["side"] != "server" || out["resource"] != "lugo_companion" {
		t.Fatalf("result = %v", out)
	}
	if values, _ := json.Marshal(out["values"]); string(values) != "[3,null]" {
		t.Fatalf("values = %s", values)
	}
}

func TestEngineIsOnlyRetriedOnce(t *testing.T) {
	f := newFixture(t, func(int, call) (string, error) { return "", live.Errorf(live.CodeNotFound, "engine_missing") })
	if code := f.code(t, "eval.lua", `{"code":"1"}`); code != live.CodeNotFound {
		t.Fatalf("code = %s", code)
	}
	if f.caller.count() != 2 {
		t.Fatalf("calls = %d, want 2", f.caller.count())
	}
}

func TestClientSideUsesTheDeclaredClient(t *testing.T) {
	f := newFixture(t, func(int, call) (string, error) { return okResult, nil })
	out, err := f.call("eval.lua", `{"code":"x","side":"client","client":"tester","resource":"garage"}`)
	if err != nil {
		t.Fatal(err)
	}
	c := f.caller.last()
	if c.side != "client" || c.client != "tester" || c.req.Resource != "garage" || out["client"] != "tester" {
		t.Fatalf("call = %+v, result = %v", c, out)
	}
	if _, err := f.call("eval.lua", `{"code":"x","side":"client"}`); err != nil || f.caller.last().client != "tester" {
		t.Fatalf("the first declared client is the default: %v %+v", err, f.caller.last())
	}
	if code := f.code(t, "eval.lua", `{"code":"x","side":"client","client":"ghost"}`); code != live.CodeNotAllowed {
		t.Fatalf("an undeclared client gives %s", code)
	}
	if code := f.code(t, "eval.lua", `{"code":"x","client":"tester"}`); code != live.CodeInvalid {
		t.Fatalf("a client on the server side gives %s", code)
	}
}

func TestInvalidArguments(t *testing.T) {
	f := newFixture(t, func(int, call) (string, error) { return okResult, nil })
	tooMany := "[" + strings.Repeat("1,", 64) + "1]"
	for name, args := range map[string]string{
		"no code":         `{}`,
		"empty code":      `{"code":""}`,
		"huge code":       `{"code":"` + strings.Repeat("x", maxCode+1) + `"}`,
		"bad side":        `{"code":"1","side":"both"}`,
		"bad resource":    `{"code":"1","resource":"a b"}`,
		"bad session":     `{"code":"1","session":"a b"}`,
		"short timeout":   `{"code":"1","timeoutMs":5}`,
		"long timeout":    `{"code":"1","timeoutMs":200000}`,
		"too many args":   `{"code":"1","args":` + tooMany + `}`,
		"args not a list": `{"code":"1","args":{"a":1}}`,
		"unknown field":   `{"code":"1","sandbox":false}`,
	} {
		if code := f.code(t, "eval.lua", args); code != live.CodeInvalid {
			t.Errorf("%s: code = %s", name, code)
		}
	}
	if f.caller.count() != 0 {
		t.Fatalf("an invalid request reached the companion %d times", f.caller.count())
	}
}

func TestScriptErrorIsAResultAndTheRunIsRecorded(t *testing.T) {
	failing := `{"ok":false,"output":"before","durationMs":2,"error":{"kind":"runtime","message":"eval:3: boom","at":"eval:3","line":3,"stack":"eval:3: in main chunk"}}`
	f := newFixture(t, func(int, call) (string, error) { return failing, nil })
	long := strings.Repeat("é", 250)
	out, err := f.call("eval.lua", `{"code":"`+long+`","args":["secret-token"],"session":"dev","resource":"garage"}`)
	if err != nil {
		t.Fatal(err)
	}
	e, _ := out["error"].(map[string]any)
	if out["ok"] != false || e["line"] != float64(3) || e["kind"] != "runtime" || out["output"] != "before" {
		t.Fatalf("result = %v", out)
	}
	entries, _, _ := f.env.Timeline.Since(0, detailed("eval.lua"), 0)
	if len(entries) != 1 {
		t.Fatalf("timeline entries = %d", len(entries))
	}
	entry := entries[0]
	if entry.Source != live.SourceAgent || entry.Kind != live.KindAction || entry.Resource != "garage" {
		t.Fatalf("entry = %+v", entry)
	}
	if got := []rune(entry.Text); len(got) != 201 || !strings.HasSuffix(entry.Text, "…") {
		t.Fatalf("the code is not cut to 200 characters: %d runes", len(got))
	}
	var data map[string]any
	_ = json.Unmarshal(entry.Data, &data)
	if data["side"] != "server" || data["session"] != "dev" || data["ok"] != false || data["error"] != "runtime: eval:3: boom" {
		t.Fatalf("data = %v", data)
	}
	if strings.Contains(string(entry.Data)+entry.Text, "secret-token") {
		t.Fatal("an argument value reached the timeline")
	}
}

func TestCompanionErrorsPropagateAndAreRecorded(t *testing.T) {
	f := newFixture(t, func(int, call) (string, error) {
		return "", live.Errorf(live.CodeUnsupported, "garage does not load the trace file")
	})
	if code := f.code(t, "eval.lua", `{"code":"1","resource":"garage"}`); code != live.CodeUnsupported {
		t.Fatalf("code = %s", code)
	}
	entries, _, _ := f.env.Timeline.Since(0, detailed("eval.lua"), 0)
	if len(entries) != 1 || !strings.Contains(string(entries[0].Data), "unsupported") {
		t.Fatalf("entries = %+v", entries)
	}
}

// detailed selects the entry of the action itself, not the registry's own
// outcome entry of the same name.
func detailed(name string) func(live.Entry) bool {
	return func(e live.Entry) bool { return e.Name == name && e.Text != "" }
}

func TestFile(t *testing.T) {
	f := newFixture(t, func(int, call) (string, error) { return okResult, nil })
	root := f.env.Workspace.Root()
	if err := os.MkdirAll(filepath.Join(root, "garage"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, text string) {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("garage/test.lua", "return 1 + 1")
	if _, err := f.call("eval.file", `{"path":"garage/test.lua","timeoutMs":1000}`); err != nil {
		t.Fatal(err)
	}
	r := f.caller.last().req
	if r.Code != "return 1 + 1" || r.Chunk != "@garage/test.lua" || !r.File {
		t.Fatalf("request = %+v", r)
	}

	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.lua"), []byte("return 'secret'"), 0o644); err != nil {
		t.Fatal(err)
	}
	write("garage/big.lua", strings.Repeat("-", maxCode+1))
	write("notes.txt", "x")
	if err := os.Mkdir(filepath.Join(root, "dir.lua"), 0o755); err != nil {
		t.Fatal(err)
	}
	linked := true
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		linked = false
	}
	if err := os.Symlink(filepath.Join(outside, "secret.lua"), filepath.Join(root, "garage", "leak.lua")); err != nil {
		linked = false
	}
	cases := []struct{ path, code string }{
		{"../x.lua", live.CodeNotAllowed},
		{"garage/../../x.lua", live.CodeNotAllowed},
		{filepath.Join(root, "garage", "test.lua"), live.CodeNotAllowed},
		{"", live.CodeNotAllowed},
		{"notes.txt", live.CodeInvalid},
		{"missing.lua", live.CodeNotFound},
		{"garage/big.lua", live.CodeInvalid},
		{"dir.lua", live.CodeInvalid},
	}
	if linked {
		cases = append(cases, struct{ path, code string }{"link/secret.lua", live.CodeNotAllowed}, struct{ path, code string }{"garage/leak.lua", live.CodeNotAllowed})
	}
	before := f.caller.count()
	for _, c := range cases {
		if got := f.code(t, "eval.file", `{"path":`+strconv.Quote(c.path)+`}`); got != c.code {
			t.Errorf("path %q: code = %s, want %s", c.path, got, c.code)
		}
	}
	if f.caller.count() != before {
		t.Fatal("a refused file reached the companion")
	}
	f.env.Workspace = workspace{}
	if code := f.code(t, "eval.file", `{"path":"garage/test.lua"}`); code != live.CodeNotConfigured {
		t.Fatalf("without a workspace: %s", code)
	}
}

func helperAnswer(values string) func(int, call) (string, error) {
	return func(int, call) (string, error) {
		return `{"ok":true,"count":1,"values":[` + values + `],"durationMs":1}`, nil
	}
}

func TestHelpers(t *testing.T) {
	f := newFixture(t, helperAnswer(`{"path":"Garage.spawnVehicle","maxHits":5}`))
	out, err := f.call("eval.probe", `{"resource":"garage","path":"Garage.spawnVehicle","condition":"args[1] == 'adder'","maxHits":5}`)
	if err != nil {
		t.Fatal(err)
	}
	r := f.caller.last().req
	if r.Code != probeSource || !r.File || r.Chunk != "=eval.probe" || r.Resource != "garage" || len(r.Args) != 1 {
		t.Fatalf("request = %+v", r)
	}
	var args map[string]any
	_ = json.Unmarshal(r.Args[0], &args)
	if args["action"] != "add" || args["path"] != "Garage.spawnVehicle" || args["condition"] != "args[1] == 'adder'" || args["maxHits"] != float64(5) {
		t.Fatalf("helper arguments = %v", args)
	}
	if out["side"] != "server" || out["resource"] != "garage" || out["maxHits"] != float64(5) {
		t.Fatalf("result = %v", out)
	}
	entries, _, _ := f.env.Timeline.Since(0, detailed("eval.probe"), 0)
	if len(entries) != 1 || !strings.Contains(entries[0].Text, "Garage.spawnVehicle") {
		t.Fatalf("timeline = %+v", entries)
	}

	for action, want := range map[string]struct{ snippet, verb string }{
		"eval.unprobe": {probeSource, "remove"}, "eval.unpatch": {patchSource, "remove"},
		"eval.probes": {probeSource, "list"}, "eval.patches": {patchSource, "list"},
	} {
		if _, err := f.call(action, `{"resource":"garage","path":"Garage.spawnVehicle"}`); action == "eval.probes" || action == "eval.patches" {
			if !strings.Contains(err.Error(), "path") {
				t.Fatalf("%s accepted a path: %v", action, err)
			}
			if _, err := f.call(action, `{"resource":"garage"}`); err != nil {
				t.Fatalf("%s: %v", action, err)
			}
		} else if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		r := f.caller.last().req
		_ = json.Unmarshal(r.Args[0], &args)
		if r.Code != want.snippet || args["action"] != want.verb {
			t.Fatalf("%s sent %q", action, args["action"])
		}
	}

	if _, err := f.call("eval.patch", `{"resource":"garage","path":"Garage.spawnVehicle","source":"function(a) return a end"}`); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(f.caller.last().req.Args[0], &args)
	if args["action"] != "add" || args["source"] != "function(a) return a end" {
		t.Fatalf("patch arguments = %v", args)
	}
}

func TestReadOnlyHelpersStayAvailableAfterAStop(t *testing.T) {
	f := newFixture(t, helperAnswer(`{"keys":[]}`))
	f.env.Registry.Stop("test")
	if _, err := f.call("eval.inspect", `{"path":"Garage"}`); err != nil {
		t.Fatalf("inspect after a stop: %v", err)
	}
	if _, err := f.call("eval.probes", `{"resource":"garage"}`); err != nil {
		t.Fatalf("probes after a stop: %v", err)
	}
	if code := f.code(t, "eval.lua", `{"code":"1"}`); code != live.CodeStopped {
		t.Fatalf("eval.lua after a stop: %s", code)
	}
	if code := f.code(t, "eval.patch", `{"resource":"garage","path":"A.b","source":"function() end"}`); code != live.CodeStopped {
		t.Fatalf("eval.patch after a stop: %s", code)
	}
}

func TestHelperFailuresKeepTheirCode(t *testing.T) {
	f := newFixture(t, helperAnswer(`{"fail":{"code":"not_found","message":"Garage.nothing is not defined"}}`))
	if code := f.code(t, "eval.probe", `{"resource":"garage","path":"Garage.nothing"}`); code != live.CodeNotFound {
		t.Fatalf("code = %s", code)
	}
	f = newFixture(t, func(int, call) (string, error) {
		return `{"ok":false,"durationMs":1,"error":{"kind":"runtime","message":"probe:1: bug"}}`, nil
	})
	if code := f.code(t, "eval.probe", `{"resource":"garage","path":"Garage.x"}`); code != live.CodeFailed {
		t.Fatalf("a broken helper gives %s", code)
	}
	for name, args := range map[string]string{
		"no resource":    `{"path":"A.b"}`,
		"no path":        `{"resource":"garage"}`,
		"bad max hits":   `{"resource":"garage","path":"A.b","maxHits":5000}`,
		"long condition": `{"resource":"garage","path":"A.b","condition":"` + strings.Repeat("x", 501) + `"}`,
		"unknown field":  `{"resource":"garage","path":"A.b","every":1}`,
	} {
		if code := f.code(t, "eval.probe", args); code != live.CodeInvalid {
			t.Errorf("%s: %s", name, code)
		}
	}
	for name, args := range map[string]string{
		"both":    `{"path":"A.b","globals":true}`,
		"neither": `{}`,
		"keys":    `{"path":"A.b","maxKeys":501}`,
	} {
		if code := f.code(t, "eval.inspect", args); code != live.CodeInvalid {
			t.Errorf("inspect %s: %s", name, code)
		}
	}
}

func waitEntry(t *testing.T, f *fixture, cursor uint64, match func(live.Entry) bool) live.Entry {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entry, err := f.env.Timeline.Wait(ctx, cursor, match)
	if err != nil {
		t.Fatalf("no matching timeline entry: %v", err)
	}
	return entry
}

func watchEntry(name string) func(live.Entry) bool {
	return func(e live.Entry) bool { return e.Name == "watch:"+name }
}

func TestWatchRecordsChangesOnly(t *testing.T) {
	var mu sync.Mutex
	value := 1
	f := newFixture(t, func(_ int, c call) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		return `{"ok":true,"count":1,"values":[` + strconv.Itoa(value) + `],"durationMs":1}`, nil
	})
	cursor := f.env.Timeline.Cursor()
	out, err := f.call("eval.watch", `{"name":"money","code":"Money","intervalMs":200,"side":"client","resource":"garage"}`)
	if err != nil {
		t.Fatal(err)
	}
	if first, _ := json.Marshal(out["first"]); string(first) != "[1]" {
		t.Fatalf("first = %s", first)
	}
	base := waitEntry(t, f, cursor, watchEntry("money"))
	if base.Kind != live.KindState || base.Source != live.SourceClient || base.Client != "tester" || base.Text != "money = 1" {
		t.Fatalf("baseline = %+v", base)
	}
	// Several unchanged samples must leave no entry.
	time.Sleep(700 * time.Millisecond)
	entries, _, _ := f.env.Timeline.Since(cursor, watchEntry("money"), 0)
	if len(entries) != 1 {
		t.Fatalf("an unchanged value produced %d entries", len(entries))
	}
	mu.Lock()
	value = 2
	mu.Unlock()
	changed := waitEntry(t, f, base.Seq, watchEntry("money"))
	var data struct {
		Values, Previous json.RawMessage
		Check            int
	}
	_ = json.Unmarshal(changed.Data, &data)
	if changed.Text != "money = 2" || string(data.Values) != "[2]" || string(data.Previous) != "[1]" || data.Check < 3 {
		t.Fatalf("change = %+v %s", changed, changed.Data)
	}

	list, err := f.call("eval.watches", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	infos, _ := list["watches"].([]any)
	if len(infos) != 1 || infos[0].(map[string]any)["changes"] != float64(2) {
		t.Fatalf("watches = %v", list)
	}
	if _, err := f.call("eval.watch", `{"name":"money","code":"Money"}`); err == nil {
		t.Fatal("a second watch with the same name started")
	}
	stopped, err := f.call("eval.unwatch", `{"name":"money"}`)
	if err != nil || stopped["changes"] != float64(2) {
		t.Fatalf("unwatch = %v, %v", stopped, err)
	}
	if code := f.code(t, "eval.unwatch", `{"name":"money"}`); code != live.CodeNotFound {
		t.Fatalf("unwatching twice: %s", code)
	}
	after := f.caller.count()
	time.Sleep(450 * time.Millisecond)
	if grew := f.caller.count() - after; grew > 1 {
		t.Fatalf("the watch kept running after unwatch: %d more calls", grew)
	}
}

func TestWatchRefusesAnExpressionThatFails(t *testing.T) {
	f := newFixture(t, func(int, call) (string, error) {
		return `{"ok":false,"durationMs":1,"error":{"kind":"runtime","message":"eval:1: nope"}}`, nil
	})
	if code := f.code(t, "eval.watch", `{"name":"bad","code":"nope()"}`); code != live.CodeFailed {
		t.Fatalf("code = %s", code)
	}
	out, _ := f.call("eval.watches", `{}`)
	if infos, _ := out["watches"].([]any); len(infos) != 0 {
		t.Fatalf("a failed watch is listed: %v", infos)
	}
	for name, args := range map[string]string{
		"name":     `{"name":"a b","code":"1"}`,
		"interval": `{"name":"a","code":"1","intervalMs":10}`,
		"duration": `{"name":"a","code":"1","durationMs":-1}`,
		"code":     `{"name":"a"}`,
	} {
		if code := f.code(t, "eval.watch", args); code != live.CodeInvalid {
			t.Errorf("%s: %s", name, code)
		}
	}
}

func TestWatchSurvivesAnUnreachableTargetQuietly(t *testing.T) {
	var mu sync.Mutex
	down := false
	f := newFixture(t, func(int, call) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if down {
			return "", live.Errorf(live.CodeUnavailable, "cannot reach the companion")
		}
		return `{"ok":true,"count":1,"values":[7],"durationMs":1}`, nil
	})
	cursor := f.env.Timeline.Cursor()
	if _, err := f.call("eval.watch", `{"name":"v","code":"V","intervalMs":200}`); err != nil {
		t.Fatal(err)
	}
	base := waitEntry(t, f, cursor, watchEntry("v"))
	mu.Lock()
	down = true
	mu.Unlock()
	gone := waitEntry(t, f, base.Seq, watchEntry("v"))
	if !strings.Contains(gone.Text, "unreachable") {
		t.Fatalf("entry = %+v", gone)
	}
	time.Sleep(700 * time.Millisecond)
	if entries, _, _ := f.env.Timeline.Since(gone.Seq, watchEntry("v"), 0); len(entries) != 0 {
		t.Fatalf("a target that stays down was reported %d more times", len(entries))
	}
	mu.Lock()
	down = false
	mu.Unlock()
	back := waitEntry(t, f, gone.Seq, watchEntry("v"))
	if back.Text != "v = 7" {
		t.Fatalf("on return: %+v", back)
	}
}

func TestWatchesEndWithTheirDurationAndTheStop(t *testing.T) {
	f := newFixture(t, func(int, call) (string, error) { return okResult, nil })
	for _, name := range []string{"short", "long"} {
		duration := ""
		if name == "short" {
			duration = `,"durationMs":300`
		}
		if _, err := f.call("eval.watch", `{"name":"`+name+`","code":"1","intervalMs":200`+duration+`}`); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		out, _ := f.call("eval.watches", `{}`)
		if infos, _ := out["watches"].([]any); len(infos) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	out, _ := f.call("eval.watches", `{}`)
	if infos, _ := out["watches"].([]any); len(infos) != 1 || infos[0].(map[string]any)["name"] != "long" {
		t.Fatalf("watches after the duration = %v", out)
	}
	f.env.Registry.Stop("emergency")
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if out, _ := f.call("eval.watches", `{}`); len(out["watches"].([]any)) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("a stop did not end the watches")
}

func TestWatchLimitAndEndOfSession(t *testing.T) {
	f := newFixture(t, func(int, call) (string, error) { return okResult, nil })
	for i := 0; i < maxWatches; i++ {
		if _, err := f.call("eval.watch", `{"name":"w`+strconv.Itoa(i)+`","code":"1","intervalMs":3600000}`); err != nil {
			t.Fatal(err)
		}
	}
	if code := f.code(t, "eval.watch", `{"name":"extra","code":"1"}`); code != live.CodeInvalid {
		t.Fatalf("the ninth watch gives %s", code)
	}
	f.cancel()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if out, _ := f.call("eval.watches", `{}`); len(out["watches"].([]any)) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the end of the session did not end the watches")
}
