package fixture

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

type call struct {
	client, method string
	params         json.RawMessage
}

// fakeCaller answers companion methods from handlers and records every call.
type fakeCaller struct {
	mu     sync.Mutex
	server map[string]func(params json.RawMessage) (any, error)
	client map[string]func(params json.RawMessage) (any, error)
	calls  []call
}

func (c *fakeCaller) answer(handlers map[string]func(json.RawMessage) (any, error), client, method string, params, out any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.calls = append(c.calls, call{client, method, data})
	handler := handlers[method]
	c.mu.Unlock()
	if handler == nil {
		return live.Errorf(live.CodeNotFound, "unknown method %s", method)
	}
	result, err := handler(data)
	if err != nil || out == nil {
		return err
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, out)
}

func (c *fakeCaller) Server(_ context.Context, method string, params, out any) error {
	return c.answer(c.server, "", method, params, out)
}

func (c *fakeCaller) Client(_ context.Context, client, method string, params, out any) error {
	return c.answer(c.client, client, method, params, out)
}

func (c *fakeCaller) count(method string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, x := range c.calls {
		if x.method == method {
			n++
		}
	}
	return n
}

func (c *fakeCaller) last(method string) json.RawMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.calls) - 1; i >= 0; i-- {
		if c.calls[i].method == method {
			return c.calls[i].params
		}
	}
	return nil
}

type rig struct {
	t      *testing.T
	env    *live.Env
	caller *fakeCaller
	f      *feature
	dir    string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	config, err := live.ParseConfig([]byte(fmt.Sprintf(`{"environment":"development","dataDir":%q,"clients":[{"name":"tester","identifier":"license:abc123"},{"name":"other","identifier":"license:def456"}]}`, dir)))
	if err != nil {
		t.Fatal(err)
	}
	timeline := live.NewTimeline()
	caller := &fakeCaller{server: map[string]func(json.RawMessage) (any, error){}, client: map[string]func(json.RawMessage) (any, error){}}
	env := &live.Env{Config: config, Timeline: timeline, Registry: live.NewRegistry(config.Limits, timeline), Companion: caller, Context: context.Background()}
	f := newFeature(env, time.Millisecond)
	f.add()
	return &rig{t: t, env: env, caller: caller, f: f, dir: dir}
}

func (r *rig) run(action string, args any) (json.RawMessage, error) {
	r.t.Helper()
	raw, _ := json.Marshal(args)
	result, err := r.env.Registry.Call(context.Background(), action, raw)
	if err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(result)
	return encoded, nil
}

func (r *rig) must(action string, args any) json.RawMessage {
	r.t.Helper()
	out, err := r.run(action, args)
	if err != nil {
		r.t.Fatalf("%s: %v", action, err)
	}
	return out
}

func codeOf(err error) string {
	if err == nil {
		return ""
	}
	return live.AsError(err).Code
}

func TestLuaCompanionModules(t *testing.T) {
	var lua string
	for _, candidate := range []string{os.Getenv("LUGO_LUA"), "lua5.4", "lua"} {
		if candidate == "" {
			continue
		}
		if path, err := exec.LookPath(candidate); err == nil {
			lua = path
			break
		}
	}
	if lua == "" {
		t.Skip("no Lua 5.4 interpreter: set LUGO_LUA")
	}
	modules, _ := filepath.Abs("../companion/resource/server/modules")
	out, err := exec.Command(lua, "testdata/lua_test.lua", modules).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}

func TestFrameworkActionsTargetDeclaredClientsOnly(t *testing.T) {
	r := newRig(t)
	r.caller.server["framework.give_item"] = func(p json.RawMessage) (any, error) {
		return map[string]any{"after": 3}, nil
	}
	if out := r.must("framework.give_item", map[string]any{"item": "bread", "count": 3, "client": "other"}); !strings.Contains(string(out), `"after":3`) {
		t.Fatalf("result = %s", out)
	}
	var sent struct {
		Identifier string `json:"identifier"`
		Item       string `json:"item"`
	}
	if err := json.Unmarshal(r.caller.last("framework.give_item"), &sent); err != nil || sent.Identifier != "license:def456" || sent.Item != "bread" {
		t.Fatalf("sent = %+v, %v", sent, err)
	}
	if _, err := r.run("framework.give_item", map[string]any{"item": "bread", "count": 1, "client": "stranger"}); codeOf(err) != live.CodeNotAllowed {
		t.Fatalf("undeclared client: %v", err)
	}
	if _, err := r.run("framework.give_item", map[string]any{"item": "bread", "count": 1, "extra": true}); codeOf(err) != live.CodeInvalid {
		t.Fatalf("unknown argument: %v", err)
	}
	r.caller.server["framework.give_item"] = func(json.RawMessage) (any, error) {
		return nil, live.Errorf(live.CodeFailed, "bread did not change by 3 (before 3, after 3)")
	}
	if _, err := r.run("framework.give_item", map[string]any{"item": "bread", "count": 3}); codeOf(err) != live.CodeFailed || !strings.Contains(err.Error(), "before 3, after 3") {
		t.Fatalf("a refusal must surface: %v", err)
	}
	for name, args := range map[string]map[string]any{
		"framework.set_money":    {"account": "bank"},
		"framework.set_metadata": {"key": "hunger", "value": nil},
	} {
		if _, err := r.run(name, args); codeOf(err) != live.CodeInvalid {
			t.Errorf("%s without a value: %v", name, err)
		}
	}
	r.caller.server["framework.set_money"] = func(p json.RawMessage) (any, error) { return map[string]any{}, nil }
	r.must("framework.set_money", map[string]any{"account": "bank", "amount": 0})
	if !strings.Contains(string(r.caller.last("framework.set_money")), `"amount":0`) {
		t.Fatal("an amount of zero must be sent")
	}
}

func TestDatabaseActionsRejectNullParameters(t *testing.T) {
	r := newRig(t)
	called := false
	r.caller.server["db.query"] = func(json.RawMessage) (any, error) { called = true; return map[string]any{"rows": []any{}}, nil }
	for _, params := range [][]any{{nil}, {[]any{1}}, {map[string]any{"a": 1}}} {
		if _, err := r.run("db.query", map[string]any{"sql": "SELECT ?", "params": params}); codeOf(err) != live.CodeInvalid {
			t.Errorf("params %v: %v", params, err)
		}
	}
	if called {
		t.Fatal("an invalid request must not reach the companion")
	}
	r.must("db.query", map[string]any{"sql": "SELECT ?, ?, ?", "params": []any{"a", 2, true}, "maxRows": 5})
	if got := string(r.caller.last("db.query")); !strings.Contains(got, `"params":["a",2,true]`) || !strings.Contains(got, `"maxRows":5`) {
		t.Fatalf("sent %s", got)
	}
}

// database is a fake table behind the companion methods db.schema, db.read,
// db.stage and db.restore.
type database struct {
	rows        []row
	columns     []map[string]any
	staged      []row
	restoreFail error
	readRaw     func() []row
	pages       int
}

func (d *database) attach(c *fakeCaller) {
	c.server["db.schema"] = func(json.RawMessage) (any, error) {
		return map[string]any{"database": "es", "tables": []any{map[string]any{"name": "users", "columns": d.columns}}}, nil
	}
	c.server["db.read"] = func(p json.RawMessage) (any, error) {
		var a struct{ Offset, Limit int }
		json.Unmarshal(p, &a)
		rows := d.rows
		if d.readRaw != nil {
			rows = d.readRaw()
		}
		end := min(a.Offset+2, len(rows)) // pages of two rows
		d.pages++
		return map[string]any{"columns": []column{{"id", "bigint"}}, "rows": rows[a.Offset:end], "more": end < len(rows)}, nil
	}
	c.server["db.stage"] = func(p json.RawMessage) (any, error) {
		var a struct{ Rows []row }
		json.Unmarshal(p, &a)
		d.staged = append(d.staged, a.Rows...)
		return map[string]any{}, nil
	}
	c.server["db.unstage"] = func(json.RawMessage) (any, error) { return map[string]any{}, nil }
	c.server["db.restore"] = func(json.RawMessage) (any, error) {
		if d.restoreFail != nil {
			return nil, d.restoreFail
		}
		d.rows = d.staged
		return map[string]any{}, nil
	}
}

func newDatabase() *database {
	return &database{
		columns: []map[string]any{{"name": "id", "type": "bigint", "key": "PRI"}, {"name": "note", "type": "text", "nullable": true}},
		rows: []row{
			{"id": "9007199254740993", "note": "café"},
			{"id": "2"}, // NULL note
			{"id": "3", "note": ""},
			{"id": "4", "note": "line\nbreak"},
			{"id": "5", "note": "x"},
		},
	}
}

func TestSnapshotAndRestoreKeepEveryValue(t *testing.T) {
	r := newRig(t)
	db := newDatabase()
	db.attach(r.caller)
	out := r.must("db.snapshot", map[string]any{"name": "before", "tables": []any{map[string]any{"table": "users", "where": map[string]any{"owner": "char1:abc", "level": 12345678901234567, "flag": true, "gone": nil}}}})
	var result snapshotResult
	json.Unmarshal(out, &result)
	if len(result.Tables) != 1 || result.Tables[0].Rows != 5 || db.pages != 3 {
		t.Fatalf("result = %+v after %d pages", result, db.pages)
	}
	info, err := os.Stat(result.Path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot file: %v, %v", info, err)
	}
	if got := string(r.caller.last("db.read")); !strings.Contains(got, `{"column":"flag","value":"1"}`) || !strings.Contains(got, `"value":"12345678901234567"`) || !strings.Contains(got, `{"column":"gone","value":null}`) {
		t.Fatalf("filters = %s", got)
	}

	original := append([]row(nil), db.rows...)
	db.rows = []row{{"id": "1"}}
	restored := r.must("db.restore", map[string]any{"name": "before"})
	if !strings.Contains(string(restored), `"verified":true`) {
		t.Fatalf("restore = %s", restored)
	}
	if !sameRows(original, db.rows) || db.rows[0]["id"] != "9007199254740993" {
		t.Fatalf("rows after restore = %v", db.rows)
	}
	if _, ok := db.rows[1]["note"]; ok {
		t.Fatal("NULL became a value")
	}
	if db.rows[2]["note"] != "" {
		t.Fatal("an empty string became NULL")
	}

	list := string(r.must("db.snapshots", map[string]any{}))
	if !strings.Contains(list, `"name":"before"`) || !strings.Contains(list, `"rows":5`) {
		t.Fatalf("list = %s", list)
	}
}

func TestSnapshotRefusesWhatItCannotCopyCompletely(t *testing.T) {
	r := newRig(t)
	db := newDatabase()
	db.attach(r.caller)
	if _, err := r.run("db.snapshot", map[string]any{"name": "big", "maxRows": 3, "tables": []any{map[string]any{"table": "users"}}}); codeOf(err) != live.CodeInvalid || !strings.Contains(err.Error(), "more than 3 rows") {
		t.Fatalf("an oversized table must fail, not be cut: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "snapshots", "big.json")); err == nil {
		t.Fatal("a failed snapshot left a file")
	}
	for name, args := range map[string]map[string]any{
		"path":      {"name": "../evil", "tables": []any{map[string]any{"table": "users"}}},
		"no tables": {"name": "x", "tables": []any{}},
		"twice":     {"name": "x", "tables": []any{map[string]any{"table": "users"}, map[string]any{"table": "users"}}},
		"object":    {"name": "x", "tables": []any{map[string]any{"table": "users", "where": map[string]any{"a": map[string]any{}}}}},
	} {
		if _, err := r.run("db.snapshot", args); codeOf(err) != live.CodeInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := r.run("db.restore", map[string]any{"name": "missing"}); codeOf(err) != live.CodeNotFound {
		t.Fatalf("missing snapshot: %v", err)
	}
}

func TestRestoreRefusesAChangedSchemaBeforeTouchingAnything(t *testing.T) {
	r := newRig(t)
	db := newDatabase()
	db.attach(r.caller)
	r.must("db.snapshot", map[string]any{"name": "s", "tables": []any{map[string]any{"table": "users"}}})
	db.columns = append(db.columns, map[string]any{"name": "extra", "type": "int"})
	_, err := r.run("db.restore", map[string]any{"name": "s"})
	if codeOf(err) != live.CodeFailed || !strings.Contains(err.Error(), "schema of users changed") {
		t.Fatalf("err = %v", err)
	}
	if r.caller.count("db.stage") != 0 || r.caller.count("db.restore") != 0 {
		t.Fatal("nothing may be staged or restored when the schema changed")
	}
}

func TestRestoreStagesInSmallRequestsAndCleansUpAfterAFailure(t *testing.T) {
	r := newRig(t)
	db := newDatabase()
	big := strings.Repeat("x", 70<<10)
	db.rows = []row{{"id": "1", "note": big}, {"id": "2", "note": big}, {"id": "3", "note": big}}
	db.attach(r.caller)
	r.must("db.snapshot", map[string]any{"name": "s", "tables": []any{map[string]any{"table": "users"}}})
	r.caller.server["db.stage"] = func(p json.RawMessage) (any, error) {
		if len(p) > 200<<10 {
			return nil, fmt.Errorf("request of %d bytes", len(p))
		}
		var a struct{ Rows []row }
		json.Unmarshal(p, &a)
		db.staged = append(db.staged, a.Rows...)
		return map[string]any{}, nil
	}
	db.restoreFail = live.Errorf(live.CodeFailed, "the restore was rolled back: Duplicate entry")
	if _, err := r.run("db.restore", map[string]any{"name": "s"}); codeOf(err) != live.CodeFailed || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("err = %v", err)
	}
	if r.caller.count("db.stage") != 3 {
		t.Fatalf("stage calls = %d, want one per row at this size", r.caller.count("db.stage"))
	}
	r.caller.server["db.stage"] = func(json.RawMessage) (any, error) { return nil, live.Errorf(live.CodeUnavailable, "down") }
	if _, err := r.run("db.restore", map[string]any{"name": "s"}); codeOf(err) != live.CodeUnavailable {
		t.Fatalf("err = %v", err)
	}
	if r.caller.count("db.unstage") != 1 || r.caller.count("db.restore") != 1 {
		t.Fatalf("unstage = %d, restore = %d", r.caller.count("db.unstage"), r.caller.count("db.restore"))
	}
}

func TestRestoreReportsAFailedVerificationAndOnlinePlayers(t *testing.T) {
	r := newRig(t)
	db := newDatabase()
	db.rows = []row{{"id": "1", "note": "owner license:abc123"}, {"id": "2"}}
	db.attach(r.caller)
	r.caller.server["framework.player"] = func(p json.RawMessage) (any, error) {
		if strings.Contains(string(p), "abc123") {
			return map[string]any{"framework": "es_extended", "characterId": "char1:abc123"}, nil
		}
		return nil, live.Errorf(live.CodeUnavailable, "the client is not connected")
	}
	r.must("db.snapshot", map[string]any{"name": "s", "tables": []any{map[string]any{"table": "users"}}})
	db.readRaw = func() []row { return []row{{"id": "1", "note": "changed by another resource"}, {"id": "2"}} }
	out := string(r.must("db.restore", map[string]any{"name": "s"}))
	for _, want := range []string{`"verified":false`, "differs from the snapshot", "online player tester", "authoritative"} {
		if !strings.Contains(out, want) {
			t.Errorf("result lacks %q: %s", want, out)
		}
	}
	if strings.Contains(out, "player other") {
		t.Error("an offline player was reported")
	}
}

// game is a fake player and the companion methods around it.
type game struct {
	player    playerRead
	world     worldRead
	applied   int
	vitals    int
	teleports []map[string]any
	worldSets []map[string]any
	lag       int // reads that still show the old state after fixture.apply
	vehicle   bool
}

func (g *game) attach(r *rig) {
	r.caller.server["fixture.read"] = func(json.RawMessage) (any, error) {
		if g.lag > 0 {
			g.lag--
			old := g.player
			old.Bucket = 99
			return old, nil
		}
		return g.player, nil
	}
	r.caller.server["fixture.apply"] = func(p json.RawMessage) (any, error) {
		g.applied++
		var a struct{ State playerRead }
		json.Unmarshal(p, &a)
		g.player.Bucket = a.State.Bucket
		g.player.Framework = a.State.Framework
		return map[string]any{"steps": []step{{Step: "job", OK: true}}, "vehicle": g.vehicle}, nil
	}
	r.caller.client["fixture.world"] = func(json.RawMessage) (any, error) { return g.world, nil }
	r.caller.client["fixture.vitals"] = func(p json.RawMessage) (any, error) {
		g.vitals++
		var a struct{ Health, Armour float64 }
		json.Unmarshal(p, &a)
		g.player.Health, g.player.Armour = a.Health, a.Armour
		return map[string]any{}, nil
	}
}

// actions registers the player.* and world.* actions another package owns.
func (g *game) actions(r *rig) {
	r.env.Registry.Add(
		live.Action{Name: "player.teleport", Input: json.RawMessage(`{"type":"object"}`), Run: func(_ context.Context, args json.RawMessage) (any, error) {
			var m map[string]any
			json.Unmarshal(args, &m)
			g.teleports = append(g.teleports, m)
			g.player.Position = vec{m["x"].(float64), m["y"].(float64), m["z"].(float64)}
			g.player.Heading = m["heading"].(float64)
			return map[string]any{"confirmed": true}, nil
		}},
		live.Action{Name: "world.set", Input: json.RawMessage(`{"type":"object"}`), Run: func(_ context.Context, args json.RawMessage) (any, error) {
			var m map[string]any
			json.Unmarshal(args, &m)
			g.worldSets = append(g.worldSets, m)
			g.world = worldRead{Hour: int(m["hour"].(float64)), Minute: int(m["minute"].(float64)), Weather: strings.ToLower(m["weather"].(string))}
			return map[string]any{}, nil
		}},
	)
}

func newGame() *game {
	g := &game{world: worldRead{Hour: 8, Minute: 30, Weather: "clear"}}
	g.player = playerRead{
		Position: vec{10, 20, 30}, Heading: 90, Health: 200, Armour: 50, Bucket: 0,
		Framework: &frameworkRead{Name: "es_extended", CharacterID: "char1:abc123", Accounts: numMap{"bank": 500}, Inventory: numMap{"bread": 2}},
	}
	g.player.Framework.Job.Name = "police"
	g.player.Framework.Job.Grade = 2
	return g
}

func TestCaptureAndResetBringTheGameBack(t *testing.T) {
	r := newRig(t)
	g := newGame()
	g.attach(r)
	g.actions(r)
	db := newDatabase()
	db.attach(r.caller)
	captured := string(r.must("fixture.capture", map[string]any{"name": "start", "tables": []any{map[string]any{"table": "users"}}}))
	if !strings.Contains(captured, `"hour":8`) || !strings.Contains(captured, `"name":"fixture-start"`) {
		t.Fatalf("capture = %s", captured)
	}
	if info, err := os.Stat(filepath.Join(r.dir, "fixtures", "start.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("fixture file: %v %v", info, err)
	}

	// The test wrecks everything the fixture covers.
	g.player.Position, g.player.Heading, g.player.Health, g.player.Armour, g.player.Bucket = vec{500, 500, 40}, 10, 20, 0, 4
	g.player.Framework = &frameworkRead{Name: "es_extended", CharacterID: "char1:abc123", Accounts: numMap{"bank": 1}, Inventory: numMap{}}
	g.world = worldRead{Hour: 23, Minute: 0, Weather: "rain"}
	db.rows = nil
	g.lag = 2
	// The fake companion only applies the bucket and the framework, as the
	// real one does; the rest has to come from the client and player.* actions.
	out := r.must("fixture.reset", map[string]any{"name": "start"})
	var result resetResult
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatal(err)
	}
	if !result.Verified || len(result.Differences) != 0 {
		t.Fatalf("reset = %s", out)
	}
	if len(g.teleports) != 1 || g.teleports[0]["client"] != "tester" || g.teleports[0]["x"] != 10.0 || g.teleports[0]["heading"] != 90.0 {
		t.Fatalf("teleports = %v", g.teleports)
	}
	if len(g.worldSets) != 1 || g.worldSets[0]["weather"] != "CLEAR" {
		t.Fatalf("world.set = %v", g.worldSets)
	}
	if len(db.rows) != 5 {
		t.Fatalf("database rows = %d", len(db.rows))
	}
	if g.lag != 0 {
		t.Fatal("the reset must wait for a lagging state to settle")
	}
	if len(result.Warnings) == 0 || !strings.Contains(result.Warnings[0], "authoritative") {
		t.Fatalf("warnings = %v", result.Warnings)
	}
	names := map[string]bool{}
	for _, s := range result.Steps {
		names[s.Step] = s.OK
	}
	for _, want := range []string{"database", "server state", "job", "health and armour", "position", "weather and time"} {
		if !names[want] {
			t.Errorf("step %q missing or failed in %+v", want, result.Steps)
		}
	}

	list := string(r.must("fixture.list", map[string]any{}))
	if !strings.Contains(list, `"name":"start"`) {
		t.Fatalf("list = %s", list)
	}
	r.must("fixture.delete", map[string]any{"name": "start"})
	for _, path := range []string{filepath.Join(r.dir, "fixtures", "start.json"), filepath.Join(r.dir, "snapshots", "fixture-start.json")} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s survived the delete", path)
		}
	}
	if _, err := r.run("fixture.reset", map[string]any{"name": "start"}); codeOf(err) != live.CodeNotFound {
		t.Fatalf("reset of a deleted fixture: %v", err)
	}
}

func TestResetReportsWhatDiffersAndWhatItCouldNotDo(t *testing.T) {
	r := newRig(t)
	g := newGame()
	g.attach(r)
	r.must("fixture.capture", map[string]any{"name": "s"})
	// player.teleport and world.set are not registered, and the client times out.
	g.player.Position = vec{900, 900, 0}
	g.player.Framework.Accounts = numMap{"bank": 1}
	r.caller.server["fixture.apply"] = func(json.RawMessage) (any, error) {
		return map[string]any{"steps": []step{{Step: "account bank", OK: false, Note: "refused"}}, "vehicle": false}, nil
	}
	r.caller.client["fixture.vitals"] = func(json.RawMessage) (any, error) {
		return nil, live.Errorf(live.CodeTimeout, "the client did not answer in time")
	}
	g.world = worldRead{Hour: 1, Minute: 0, Weather: "rain"}
	out := r.must("fixture.reset", map[string]any{"name": "s"})
	var result resetResult
	json.Unmarshal(out, &result)
	if result.Verified {
		t.Fatalf("a failed reset was reported as verified: %s", out)
	}
	fields := map[string]bool{}
	for _, d := range result.Differences {
		fields[d.Field] = true
	}
	for _, want := range []string{"position", "accounts.bank", "weather", "time"} {
		if !fields[want] {
			t.Errorf("difference %q missing from %s", want, out)
		}
	}
	failed := map[string]string{}
	for _, s := range result.Steps {
		if !s.OK {
			failed[s.Step] = s.Note
		}
	}
	if failed["account bank"] != "refused" || !strings.Contains(failed["health and armour"], "did not answer") || !strings.Contains(failed["position"], "unknown action") {
		t.Fatalf("failed steps = %v", failed)
	}
}

func TestCaptureNeedsAConnectedPlayerButToleratesAMissingWorld(t *testing.T) {
	r := newRig(t)
	if _, err := r.run("fixture.capture", map[string]any{"name": "s"}); codeOf(err) != live.CodeNotFound {
		t.Fatalf("without a companion answer: %v", err)
	}
	g := newGame()
	g.attach(r)
	delete(r.caller.client, "fixture.world")
	out := string(r.must("fixture.capture", map[string]any{"name": "s"}))
	if !strings.Contains(out, "weather and time were not captured") {
		t.Fatalf("capture = %s", out)
	}
	if _, err := r.run("fixture.capture", map[string]any{"name": "bad/name"}); codeOf(err) != live.CodeInvalid {
		t.Fatalf("bad name: %v", err)
	}
	if again := string(r.must("fixture.capture", map[string]any{"name": "s"})); !strings.Contains(again, `"replaced":true`) {
		t.Fatalf("second capture = %s", again)
	}
}

func TestDiffPlayerTolerances(t *testing.T) {
	want := newGame().player
	got := want
	got.Position = vec{10.5, 20, 30}
	got.Heading = 100
	got.Health = 199.5
	if d := diffPlayer(want, got); len(d) != 0 {
		t.Fatalf("small drift must pass: %v", d)
	}
	got.Heading = 359 // wraps around: 90 to 359 is 91 degrees
	got.Armour = 10
	got.Bucket = 2
	got.Vehicle = &vehicleRead{NetID: 4}
	d := diffPlayer(want, got)
	fields := map[string]bool{}
	for _, x := range d {
		fields[x.Field] = true
	}
	for _, f := range []string{"heading", "armour", "bucket", "vehicle"} {
		if !fields[f] {
			t.Errorf("%s not reported in %v", f, d)
		}
	}
	if angle(359, 1) != 2 || clockGap(worldRead{Hour: 23, Minute: 59}, worldRead{Hour: 0, Minute: 1}) != 2 {
		t.Fatal("angles and clocks wrap around")
	}
	got = want
	got.Framework = &frameworkRead{Name: "es_extended", CharacterID: "another"}
	if d := diffPlayer(want, got); len(d) != 1 || d[0].Field != "framework" {
		t.Fatalf("another character: %v", d)
	}
}

func TestRegisterAddsEveryAction(t *testing.T) {
	r := newRig(t)
	env := &live.Env{Config: r.env.Config, Timeline: r.env.Timeline, Registry: live.NewRegistry(r.env.Config.Limits, r.env.Timeline)}
	if err := Register(env); err != nil {
		t.Fatal(err)
	}
	if n := len(env.Registry.Actions()); n != 17 {
		t.Fatalf("%d actions registered", n)
	}
	// No companion configured: actions fail cleanly instead of panicking.
	if _, err := env.Registry.Call(context.Background(), "framework.info", nil); codeOf(err) != live.CodeNotConfigured {
		t.Fatalf("err = %v", err)
	}
}

func TestEmptyMapsFromTheCompanionDecode(t *testing.T) {
	var f frameworkRead
	if err := json.Unmarshal([]byte(`{"accounts":[],"inventory":[]}`), &f); err != nil {
		t.Fatal(err)
	}
	var r row
	if err := json.Unmarshal([]byte(`[]`), &r); err != nil || r == nil {
		t.Fatalf("row = %v, %v", r, err)
	}
}
