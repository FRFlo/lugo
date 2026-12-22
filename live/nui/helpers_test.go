package nui

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

// testEnv is a live environment with one client reaching devtoolsURL.
type testEnv struct {
	*live.Env
	t *testing.T
}

func newTestEnv(t *testing.T, devtoolsURL string) *testEnv {
	t.Helper()
	config, err := live.ParseConfig([]byte(fmt.Sprintf(`{"environment":"development","dataDir":%q,"clients":[{"name":"main","identifier":"license:abc","devToolsUrl":%q}]}`, t.TempDir(), devtoolsURL)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	timeline := live.NewTimeline()
	env := &live.Env{Config: config, Timeline: timeline, Registry: live.NewRegistry(config.Limits, timeline), Context: ctx}
	return &testEnv{Env: env, t: t}
}

// call runs an action and returns its JSON result as a map.
func (e *testEnv) call(action string, args any) (map[string]any, error) {
	e.t.Helper()
	data, _ := json.Marshal(args)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result, err := e.Registry.Call(ctx, action, data)
	if err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(result)
	var out map[string]any
	if err := json.Unmarshal(encoded, &out); err != nil {
		e.t.Fatalf("%s: result is not an object: %s", action, encoded)
	}
	return out, nil
}

func (e *testEnv) must(action string, args any) map[string]any {
	e.t.Helper()
	out, err := e.call(action, args)
	if err != nil {
		e.t.Fatalf("%s %v: %v", action, args, err)
	}
	return out
}

func (e *testEnv) code(action string, args any) string {
	e.t.Helper()
	_, err := e.call(action, args)
	if err == nil {
		e.t.Fatalf("%s %v: expected an error", action, args)
	}
	return live.AsError(err).Code
}
