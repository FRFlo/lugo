package companion

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

const testToken = "0123456789abcdef0123456789abcdef-test"

type fakeWorkspace struct {
	root    string
	symbols []live.Symbol
}

func (f fakeWorkspace) Root() string               { return f.root }
func (f fakeWorkspace) Resources() []live.Resource { return nil }
func (f fakeWorkspace) Symbols() []live.Symbol     { return f.symbols }
func (f fakeWorkspace) ResourceOf(string) string   { return "" }
func (f fakeWorkspace) Resolve(path string) string {
	if path == "garage/server/main.lua" {
		return "resources/garage/server/main.lua"
	}
	return ""
}

// newEnv builds an environment whose companion lives at url.
func newEnv(t *testing.T, url string, mutate ...func(map[string]any)) *live.Env {
	t.Helper()
	t.Setenv("LUGO_TEST_TOKEN", testToken)
	raw := map[string]any{
		"environment": "development",
		"server":      map[string]any{"address": "127.0.0.1:30120"},
		"companion":   map[string]any{"url": url, "token": map[string]any{"env": "LUGO_TEST_TOKEN"}},
		"clients":     []any{map[string]any{"name": "alice", "identifier": "license:abc"}},
		"dataDir":     t.TempDir(),
	}
	for _, m := range mutate {
		m(raw)
	}
	data, _ := json.Marshal(raw)
	config, err := live.ParseConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	timeline := live.NewTimeline()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	env := &live.Env{Config: config, Timeline: timeline, Registry: live.NewRegistry(config.Limits, timeline), Context: ctx, Workspace: fakeWorkspace{root: t.TempDir()}}
	env.Companion = New(env)
	return env
}

func call(t *testing.T, env *live.Env, action string, args any) (any, error) {
	t.Helper()
	data, _ := json.Marshal(args)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return env.Registry.Call(ctx, action, data)
}

func mustCall(t *testing.T, env *live.Env, action string, args any) map[string]any {
	t.Helper()
	result, err := call(t, env, action, args)
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	data, _ := json.Marshal(result)
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("%s result %s: %v", action, data, err)
	}
	return out
}

func wantCode(t *testing.T, err error, code string) *live.Error {
	t.Helper()
	e := live.AsError(err)
	if err == nil || e.Code != code {
		t.Fatalf("want error code %s, got %v", code, err)
	}
	return e
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", fmt.Sprint(what))
}
