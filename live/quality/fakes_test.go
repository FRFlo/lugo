package quality

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

// traceFrame is the script time of each resource in one frame, in ms.
type traceFrame map[string]float64

// buildTrace writes what Profiler.cpp ConvertToJSON writes: metadata, one
// BeginFrame / ActivateLayerTree pair per frame, resource scopes on thread 2
// and, for resources listed in functions, Lua scopes on their own thread.
func buildTrace(frames []traceFrame, functions map[string][][3]any, heap map[string]int64) []byte {
	var events []map[string]any
	add := func(e map[string]any) { events = append(events, e) }
	add(map[string]any{"cat": "__metadata", "name": "thread_name", "ph": "M", "ts": 0, "pid": 1, "tid": 1, "args": map[string]any{"name": "CrBrowserMain"}})
	add(map[string]any{"cat": "__metadata", "name": "thread_name", "ph": "M", "ts": 0, "pid": 1, "tid": 2, "args": map[string]any{"name": "CrRendererMain"}})
	names := make([]string, 0, len(functions))
	for name := range functions {
		names = append(names, name)
	}
	tids := map[string]int{}
	for i, name := range sortedStrings(names) {
		tids[name] = 3 + i
		add(map[string]any{"cat": "__metadata", "name": "thread_name", "ph": "M", "ts": 0, "pid": 1, "tid": 3 + i, "args": map[string]any{"name": name}})
	}
	ts := 1000.0
	for _, frame := range frames {
		begin := ts
		add(map[string]any{"cat": "disabled-by-default-devtools.timeline.frame", "name": "BeginFrame", "ph": "I", "ts": ts, "pid": 1, "tid": 1, "s": "t", "args": map[string]any{"layerTreeId": nil}})
		add(map[string]any{"cat": "blink.user_timing", "name": "Resource Manager Tick", "ph": "B", "ts": ts, "pid": 1, "tid": 2})
		for _, resource := range sortedStrings(keys(frame)) {
			cause := "tick"
			label := resource
			if strings.Contains(resource, "#") {
				label, cause = strings.Split(resource, "#")[0], "event:"+strings.Split(resource, "#")[1]
			}
			add(map[string]any{"cat": "blink.user_timing", "name": fmt.Sprintf("%s (%s)", label, cause), "ph": "B", "ts": ts, "pid": 1, "tid": 2})
			if calls, ok := functions[label]; ok {
				inner := ts
				for _, call := range calls {
					add(map[string]any{"cat": "blink.user_timing", "name": call[0], "ph": "B", "ts": inner, "pid": 1, "tid": tids[label]})
					inner += call[1].(float64) * 1000
					add(map[string]any{"cat": "blink.user_timing", "name": call[0], "ph": "E", "ts": inner, "pid": 1, "tid": tids[label]})
				}
				if size, ok := heap[label]; ok {
					add(map[string]any{"cat": "disabled-by-default-devtools.timeline", "name": "UpdateCounters", "ph": "I", "s": "g", "ts": inner, "pid": 1, "tid": tids[label], "args": map[string]any{"data": map[string]any{"jsHeapSizeUsed": size}}})
				}
			}
			ts += frame[resource] * 1000
			add(map[string]any{"cat": "blink.user_timing", "name": fmt.Sprintf("%s (%s)", label, cause), "ph": "E", "ts": ts, "pid": 1, "tid": 2})
		}
		ts += 500
		add(map[string]any{"cat": "blink.user_timing", "name": "Resource Manager Tick", "ph": "E", "ts": ts, "pid": 1, "tid": 2})
		add(map[string]any{"cat": "disabled-by-default-devtools.timeline.frame", "name": "ActivateLayerTree", "ph": "I", "ts": ts, "pid": 1, "tid": 1, "s": "t", "args": map[string]any{"layerTreeId": nil, "frameId": 0}})
		add(map[string]any{"cat": "disabled-by-default-devtools.timeline.frame", "name": "DrawFrame", "ph": "I", "ts": ts, "pid": 1, "tid": 1, "s": "t", "args": map[string]any{"layerTreeId": nil}})
		add(map[string]any{"cat": "disabled-by-default-devtools.screenshot", "name": "Screenshot", "id": 0, "ph": "O", "ts": ts, "pid": 1, "tid": 1, "args": map[string]any{"snapshot": strings.Repeat("/9j/4AAQ", 100)}})
		ts += 4000
		_ = begin
	}
	data, _ := json.Marshal(map[string]any{"traceEvents": events})
	return data
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func sortedStrings(s []string) []string {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
	return s
}

// fakeCompanion answers the quality.* methods like lugo_companion does.
type fakeCompanion struct {
	mu      sync.Mutex
	file    []byte
	chunk   int
	pingErr error
	pings   int
	frames  *ClientFrames
	removed bool
	missing bool
	calls   []string
	written string
}

func reply(out, value any) error {
	if out == nil {
		return nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func (f *fakeCompanion) Server(_ context.Context, method string, params, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method)
	switch method {
	case "quality.profile_target":
		return reply(out, map[string]string{"file": "lugo-profile-1.json", "path": "/srv/resources/lugo_companion/lugo-profile-1.json"})
	case "quality.profile_stat":
		if f.missing || f.file == nil {
			return reply(out, map[string]any{"exists": false, "size": 0})
		}
		return reply(out, map[string]any{"exists": true, "size": len(f.file)})
	case "quality.profile_read":
		var p struct {
			Offset int
			Length int
		}
		_ = reply(&p, params)
		end := min(p.Offset+min(p.Length, f.chunk), len(f.file))
		return reply(out, map[string]any{"data": string(f.file[p.Offset:end]), "next": end, "size": len(f.file), "done": end >= len(f.file)})
	case "quality.profile_release":
		return reply(out, map[string]any{"removed": f.removed})
	case "quality.ping":
		f.pings++
		return f.pingErr
	}
	return live.Errorf(live.CodeNotFound, "unknown method %s", method)
}

func (f *fakeCompanion) Client(_ context.Context, _, method string, _, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if method == "quality.frames" {
		if f.frames == nil {
			return live.Errorf(live.CodeUnavailable, "client offline")
		}
		return reply(out, f.frames)
	}
	return live.Errorf(live.CodeNotFound, "unknown method %s", method)
}

// testEnv builds an environment whose registry holds the actions the quality
// package calls, as recording fakes.
func testEnv(t *testing.T, companion live.Caller) (*live.Env, *[]string) {
	t.Helper()
	config, err := live.ParseConfig([]byte(fmt.Sprintf(`{"environment":"development","server":{"address":"127.0.0.1:30120"},"dataDir":%q,
	  "companion":{"token":{"env":"X"}},"clients":[{"name":"main","identifier":"license:abc","consoleAddress":"127.0.0.1:1"}]}`, t.TempDir())))
	if err != nil {
		t.Fatal(err)
	}
	timeline := live.NewTimeline()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	env := &live.Env{
		Config: config, Timeline: timeline, Companion: companion, Context: ctx,
		Registry: live.NewRegistry(live.LimitsConfig{MaxActions: 100000, MaxRestarts: 10, MaxMinutes: 600, ActionTimeoutSec: 60}, timeline),
	}
	return env, new([]string)
}

func noSleep(context.Context, time.Duration) error { return nil }

func addAction(env *live.Env, name string, readOnly bool, run func(args json.RawMessage) (any, error)) {
	env.Registry.Add(live.Action{Name: name, ReadOnly: readOnly, Input: json.RawMessage(`{"type":"object"}`),
		Run: func(_ context.Context, args json.RawMessage) (any, error) { return run(args) }})
}

type fakeWorkspace struct {
	resources []live.Resource
	symbols   []live.Symbol
	resolve   map[string]string
}

func (w fakeWorkspace) Root() string               { return "/workspace" }
func (w fakeWorkspace) Resources() []live.Resource { return w.resources }
func (w fakeWorkspace) Symbols() []live.Symbol     { return w.symbols }
func (w fakeWorkspace) ResourceOf(string) string   { return "" }
func (w fakeWorkspace) Resolve(path string) string { return w.resolve[strings.TrimPrefix(path, "@")] }
