package quality

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/FRFlo/lugo/live"
)

func alphaTrace(ms float64, extra ...float64) []byte {
	frames := make([]traceFrame, 5)
	for i := range frames {
		frames[i] = traceFrame{"alpha": ms}
		if len(extra) > 0 {
			frames[i]["alpha"] += extra[i%len(extra)]
		}
	}
	return buildTrace(frames, nil, nil)
}

type perfFixture struct {
	env       *live.Env
	companion *fakeCompanion
	perf      *perf
	mu        sync.Mutex
	commands  []string
	traces    [][]byte
}

func newPerfFixture(t *testing.T) *perfFixture {
	t.Helper()
	f := &perfFixture{companion: &fakeCompanion{chunk: 700, removed: true}}
	f.env, _ = testEnv(t, f.companion)
	record := func(args json.RawMessage) (any, error) {
		var a struct{ Command string }
		_ = json.Unmarshal(args, &a)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.commands = append(f.commands, a.Command)
		if strings.HasPrefix(a.Command, "profiler saveJSON") && len(f.traces) > 0 {
			f.companion.mu.Lock()
			f.companion.file, f.traces = f.traces[0], f.traces[1:]
			f.companion.mu.Unlock()
		}
		return map[string]any{}, nil
	}
	addAction(f.env, "server.command", false, record)
	addAction(f.env, "game.command", false, record)
	f.perf = newPerf(f.env)
	f.perf.sleep = noSleep
	f.env.Registry.Add(f.perf.actions()...)
	return f
}

func (f *perfFixture) call(t *testing.T, action string, args string) (map[string]any, error) {
	t.Helper()
	result, err := f.env.Registry.Call(context.Background(), action, json.RawMessage(args))
	if err != nil {
		return nil, err
	}
	data, _ := json.Marshal(result)
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out, nil
}

func TestMeasureServer(t *testing.T) {
	f := newPerfFixture(t)
	f.traces = [][]byte{alphaTrace(2)}
	f.companion.removed = false
	out, err := f.call(t, "perf.measure", `{"seconds":3}`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"profiler record start", "profiler record stop", `profiler saveJSON "/srv/resources/lugo_companion/lugo-profile-1.json"`}
	if strings.Join(f.commands, "|") != strings.Join(want, "|") {
		t.Errorf("commands = %q", f.commands)
	}
	resources := out["resources"].([]any)
	if r := resources[0].(map[string]any); r["resource"] != "alpha" || r["avgMs"].(float64) != 2 {
		t.Errorf("resources = %v", resources)
	}
	if !strings.Contains(strings.Join(toStrings(out["notes"]), " "), "could not be removed") {
		t.Errorf("a leftover file must be reported: %v", out["notes"])
	}
}

func toStrings(v any) []string {
	var out []string
	for _, s := range v.([]any) {
		out = append(out, s.(string))
	}
	return out
}

func TestMeasureDetailUsesResourceProfiler(t *testing.T) {
	f := newPerfFixture(t)
	f.traces = [][]byte{alphaTrace(2)}
	if _, err := f.call(t, "perf.measure", `{"seconds":1,"detail":true,"resource":"alpha"}`); err != nil {
		t.Fatal(err)
	}
	if f.commands[0] != "profiler resource alpha -1" || f.commands[1] != "profiler resource stop" {
		t.Errorf("commands = %q", f.commands)
	}
}

func TestMeasureServerWithoutProfileFile(t *testing.T) {
	f := newPerfFixture(t)
	f.companion.missing = true
	_, err := f.call(t, "perf.measure", `{"seconds":1}`)
	if e := live.AsError(err); e == nil || e.Code != live.CodeUnsupported || !strings.Contains(e.Message, "lugo-profile-1.json") {
		t.Errorf("err = %v", err)
	}
	if f.commands[len(f.commands)-2] != "profiler record stop" {
		t.Errorf("the recording must be stopped: %q", f.commands)
	}
}

func TestMeasureRejectsUnsafeInput(t *testing.T) {
	f := newPerfFixture(t)
	for _, args := range []string{`{"resource":"a; quit"}`, `{"seconds":61}`, `{"side":"both"}`, `{"seconds":0,"side":"client","client":"nobody"}`} {
		_, err := f.call(t, "perf.measure", args)
		if e := live.AsError(err); e == nil || (e.Code != live.CodeInvalid && e.Code != live.CodeNotAllowed) {
			t.Errorf("%s: err = %v", args, err)
		}
	}
	if len(f.commands) != 0 {
		t.Errorf("nothing may reach the server: %q", f.commands)
	}
}

func TestMeasureClient(t *testing.T) {
	f := newPerfFixture(t)
	body := alphaTrace(3)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write(body)
	}))
	defer srv.Close()
	f.env.Config.Clients[0].ConsoleAddress = strings.TrimPrefix(srv.URL, "http://")
	f.companion.frames = &ClientFrames{Frames: 600, FPS: 60, FrameMs: Dist{Avg: 16.6, P95: 20, Max: 40}}
	out, err := f.call(t, "perf.measure", `{"side":"client","seconds":2}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.commands, "|") != "profiler record start|profiler record stop|profiler view" {
		t.Errorf("commands = %q", f.commands)
	}
	if out["clientFrames"].(map[string]any)["fps"].(float64) != 60 {
		t.Errorf("client frames missing: %v", out)
	}
	// The same recording served again is not a new profile.
	_, err = f.call(t, "perf.measure", `{"side":"client","seconds":2}`)
	if e := live.AsError(err); e == nil || e.Code != live.CodeTimeout {
		t.Errorf("stale profile err = %v", err)
	}
	if hits < clientFetchTries {
		t.Errorf("hits = %d", hits)
	}
}

func TestMeasureClientUnreachableAndFramesFailure(t *testing.T) {
	f := newPerfFixture(t)
	_, err := f.call(t, "perf.measure", `{"side":"client","seconds":1}`)
	if e := live.AsError(err); e == nil || e.Code != live.CodeUnsupported || !strings.Contains(e.Message, "127.0.0.1:1") {
		t.Errorf("err = %v", err)
	}
	if f.commands[1] != "profiler record stop" {
		t.Errorf("recording must be stopped: %q", f.commands)
	}
}

func TestBaselineAndCompare(t *testing.T) {
	f := newPerfFixture(t)
	f.traces = [][]byte{alphaTrace(2), alphaTrace(2.02), alphaTrace(1.98)}
	if _, err := f.call(t, "perf.baseline", `{"name":"before","seconds":1}`); err != nil {
		t.Fatal(err)
	}
	f.traces = [][]byte{alphaTrace(4), alphaTrace(4.05), alphaTrace(3.95)}
	out, err := f.call(t, "perf.compare", `{"name":"before","seconds":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if out["verdict"] != verdictRegression {
		t.Fatalf("verdict = %v: %v", out["verdict"], out)
	}
	first := out["metrics"].([]any)[0].(map[string]any)
	if first["name"] != "alpha" || first["verdict"] != verdictRegression {
		t.Errorf("first metric = %v", first)
	}

	// Runs that differ by more than the change: refuse to conclude.
	f.traces = [][]byte{alphaTrace(1), alphaTrace(4), alphaTrace(3)}
	out, err = f.call(t, "perf.compare", `{"name":"before","seconds":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if out["verdict"] != verdictInconclusive {
		t.Errorf("noisy compare verdict = %v", out["verdict"])
	}
}

func TestCompareErrors(t *testing.T) {
	f := newPerfFixture(t)
	_, err := f.call(t, "perf.compare", `{"name":"missing"}`)
	if e := live.AsError(err); e == nil || e.Code != live.CodeNotFound {
		t.Errorf("err = %v", err)
	}
	_, err = f.call(t, "perf.baseline", `{"name":"../escape"}`)
	if e := live.AsError(err); e == nil || e.Code != live.CodeInvalid {
		t.Errorf("err = %v", err)
	}
	_, err = f.call(t, "perf.baseline", `{"name":"x","runs":1}`)
	if e := live.AsError(err); e == nil || e.Code != live.CodeInvalid {
		t.Errorf("err = %v", err)
	}
}

func TestHotspotsMapToWorkspace(t *testing.T) {
	f := newPerfFixture(t)
	f.env.Workspace = fakeWorkspace{resolve: map[string]string{"alpha/server/main.lua": "resources/alpha/server/main.lua"}}
	f.traces = [][]byte{buildTrace([]traceFrame{{"alpha": 5, "beta": 1}, {"alpha": 5, "beta": 1}}, map[string][][3]any{
		"alpha": {{"load (alpha/server/main.lua:12)", 3.0, nil}},
	}, nil)}
	out, err := f.call(t, "perf.hotspots", `{"resource":"alpha","kind":"function"}`)
	if err != nil {
		t.Fatal(err)
	}
	spots := out["hotspots"].([]any)
	if len(spots) != 1 {
		t.Fatalf("hotspots = %v", spots)
	}
	spot := spots[0].(map[string]any)
	if spot["file"] != "resources/alpha/server/main.lua" || spot["line"].(float64) != 12 || spot["name"] != "load" {
		t.Errorf("spot = %v", spot)
	}
	if f.commands[0] != "profiler resource alpha -1" {
		t.Errorf("commands = %q", f.commands)
	}
	if _, err := f.call(t, "perf.hotspots", `{}`); err == nil {
		t.Error("resource is required")
	}
}

func TestChunkReaderFailure(t *testing.T) {
	r := &chunkReader{ctx: context.Background(), call: func(int64) (chunk, error) { return chunk{}, nil }}
	if _, err := r.Read(make([]byte, 4)); err == nil {
		t.Error("a companion that returns nothing must fail, not loop")
	}
}
