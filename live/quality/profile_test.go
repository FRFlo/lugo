package quality

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

func approx(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestParseProfileResourceTimes(t *testing.T) {
	trace := buildTrace([]traceFrame{
		{"alpha": 2, "beta": 1},
		{"alpha": 4, "beta#chat:message": 3},
		{"alpha": 2},
		{"alpha": 2},
	}, nil, nil)
	p, err := ParseProfile(bytes.NewReader(trace))
	if err != nil {
		t.Fatal(err)
	}
	if p.Frames != 4 {
		t.Fatalf("frames = %d", p.Frames)
	}
	by := map[string]ResourceStat{}
	for _, r := range p.Resources {
		by[r.Resource] = r
	}
	approx(t, "alpha avg", by["alpha"].AvgMs, 2.5)
	approx(t, "alpha max", by["alpha"].MaxMs, 4)
	approx(t, "alpha p95", by["alpha"].P95Ms, 4)
	// A resource absent from a frame cost nothing in it.
	approx(t, "beta avg", by["beta"].AvgMs, 1)
	approx(t, "beta max", by["beta"].MaxMs, 3)
	if p.Resources[0].Resource != "alpha" {
		t.Errorf("slowest first expected, got %v", p.Resources[0].Resource)
	}
	approx(t, "frame avg", p.FrameMs.Avg, (3.5+7.5+2.5+2.5)/4)
}

func TestParseProfileHotspotsAndMemory(t *testing.T) {
	trace := buildTrace([]traceFrame{{"alpha": 5}, {"alpha": 5}}, map[string][][3]any{
		"alpha": {{"load (alpha/server/main.lua:12)", 3.0, nil}, {"unknown (alpha/server/util.lua:7)", 1.0, nil}},
	}, map[string]int64{"alpha": 2048})
	p, err := ParseProfile(bytes.NewReader(trace))
	if err != nil {
		t.Fatal(err)
	}
	var load *Hotspot
	for i, h := range p.Hotspots {
		if h.Kind == "function" && h.Name == "load" {
			load = &p.Hotspots[i]
		}
	}
	if load == nil {
		t.Fatalf("function hotspot missing: %+v", p.Hotspots)
	}
	if load.Source != "alpha/server/main.lua" || load.Line != 12 || load.Calls != 2 {
		t.Errorf("hotspot = %+v", load)
	}
	approx(t, "load total", load.TotalMs, 6)
	if p.Resources[0].MemoryKB != 2 {
		t.Errorf("memory = %v KB", p.Resources[0].MemoryKB)
	}
}

func TestParseProfileMalformed(t *testing.T) {
	for name, input := range map[string]string{
		"empty":        ``,
		"not object":   `[]`,
		"no events":    `{"other":1}`,
		"no frame":     `{"traceEvents":[{"ph":"M","name":"thread_name","tid":1,"args":{"name":"x"}}]}`,
		"empty events": `{"traceEvents":[]}`,
		"truncated":    `{"traceEvents":[{"ph":"I","name":"BeginFrame","ts":1,"tid":1},`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseProfile(strings.NewReader(input)); err == nil {
				t.Error("expected an error")
			}
		})
	}
}

func TestSplitFunction(t *testing.T) {
	for in, want := range map[string][3]any{
		"load (res/a.lua:12)":    {"load", "res/a.lua", 12},
		"main chunk (res/a.lua)": {"main chunk", "res/a.lua", 0},
		"print [C]":              {"print [C]", "", 0},
		"?":                      {"?", "", 0},
	} {
		name, source, line := splitFunction(in)
		if name != want[0] || source != want[1] || line != want[2] {
			t.Errorf("%q = %q %q %d", in, name, source, line)
		}
	}
}
