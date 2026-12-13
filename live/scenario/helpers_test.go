package scenario

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

type fakeWorkspace struct {
	root      string
	resources []live.Resource
	symbols   []live.Symbol
	owners    map[string]string
}

func (w *fakeWorkspace) Root() string               { return w.root }
func (w *fakeWorkspace) Resources() []live.Resource { return w.resources }
func (w *fakeWorkspace) Symbols() []live.Symbol     { return w.symbols }
func (w *fakeWorkspace) Resolve(p string) string    { return p }
func (w *fakeWorkspace) ResourceOf(p string) string {
	for prefix, name := range w.owners {
		if strings.HasPrefix(p, prefix) {
			return name
		}
	}
	return ""
}

type png []byte

func (p png) ImagePNG() ([]byte, error) { return p, nil }

// world is the fake game: actions record what they were asked to do.
type world struct {
	mu    sync.Mutex
	calls []string
	flaky int
}

func (w *world) record(call string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls = append(w.calls, call)
}

func (w *world) log() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string{}, w.calls...)
}

type testEnv struct {
	env   *live.Env
	f     *feature
	world *world
	ws    *fakeWorkspace
	ctx   context.Context
}

func schema(props string) json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{` + props + `}}`)
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	tl := live.NewTimeline()
	limits := live.LimitsConfig{MaxActions: 1000, MaxRestarts: 50, MaxMinutes: 60, ActionTimeoutSec: 5}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ws := &fakeWorkspace{root: t.TempDir(), owners: map[string]string{}}
	env := &live.Env{
		Config:    &live.Config{DataDir: t.TempDir(), ScenarioDir: ".lugo/scenarios", Limits: limits},
		Registry:  live.NewRegistry(limits, tl),
		Timeline:  tl,
		Workspace: ws,
		Context:   ctx,
	}
	w := &world{}
	state := 0
	env.Registry.Add(
		live.Action{Name: "test.echo", Input: schema(`"value":{},"client":{}`), Run: func(_ context.Context, args json.RawMessage) (any, error) {
			var in map[string]any
			_ = json.Unmarshal(args, &in)
			w.record("echo " + string(args))
			return in, nil
		}},
		live.Action{Name: "test.state", ReadOnly: true, Input: schema(``), Run: func(context.Context, json.RawMessage) (any, error) {
			state++
			return map[string]any{"n": state, "pos": map[string]any{"x": 1.0, "y": 2.0, "z": 3.0}, "list": []any{"a", "b"}}, nil
		}},
		live.Action{Name: "test.fire", Input: schema(`"name":{}`), Run: func(_ context.Context, args json.RawMessage) (any, error) {
			var in struct{ Name string }
			_ = json.Unmarshal(args, &in)
			env.Timeline.Append(live.Entry{Source: live.SourceServer, Kind: live.KindEvent, Name: in.Name, Data: json.RawMessage(`{"player":{"id":7},"tags":["a","b"]}`)})
			return map[string]any{"fired": in.Name}, nil
		}},
		live.Action{Name: "test.error", Input: schema(``), Run: func(context.Context, json.RawMessage) (any, error) {
			return nil, live.Errorf(live.CodeNotFound, "no such thing")
		}},
		live.Action{Name: "test.flaky", Input: schema(``), Run: func(context.Context, json.RawMessage) (any, error) {
			w.mu.Lock()
			w.flaky++
			n := w.flaky
			w.mu.Unlock()
			if n%2 == 0 {
				return nil, live.Errorf(live.CodeFailed, "flaked")
			}
			return map[string]any{"n": n}, nil
		}},
		live.Action{Name: "test.slow", Input: schema(``), Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
			w.record("slow")
			<-ctx.Done()
			return nil, ctx.Err()
		}},
		live.Action{Name: "game.capture", Input: schema(`"client":{}`), Run: func(context.Context, json.RawMessage) (any, error) {
			return png("\x89PNG-fake"), nil
		}},
	)
	f := &feature{env: env, locale: "en", teardownTimeout: 2 * time.Second}
	f.add()
	return &testEnv{env: env, f: f, world: w, ws: ws, ctx: ctx}
}

func (e *testEnv) call(t *testing.T, action string, args any) (any, error) {
	t.Helper()
	data, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return e.env.Registry.Call(e.ctx, action, data)
}

// run executes an inline scenario given as JSON and returns the summary.
func (e *testEnv) run(t *testing.T, scenario string, extra ...string) *Summary {
	t.Helper()
	args := `{"scenario":` + scenario
	for _, field := range extra {
		args += "," + field
	}
	result, err := e.env.Registry.Call(e.ctx, "scenario.run", json.RawMessage(args+"}"))
	if err != nil {
		t.Fatalf("scenario.run: %v", err)
	}
	return result.(*Summary)
}

func readJSON(t *testing.T, path string) Report {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var report Report
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	return report
}

func mustContain(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Fatalf("%q does not contain %q", got, want)
		}
	}
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
