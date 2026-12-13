package quality

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The profiler writes a Chrome trace (Profiler.cpp, ConvertToJSON). Timestamps
// are microseconds. Thread 1 carries BeginFrame / ActivateLayerTree instants,
// thread 2 the "<resource> (tick)" and "<resource> (event:<name>)" scopes of
// every resource, and with "profiler resource" each profiled resource gets its
// own thread (named after the resource) holding one scope per Lua function
// "<name> (<source>:<line>)" plus jsHeapSizeUsed counters in bytes.
const (
	threadFrames   = 1
	threadResource = 2
)

type traceEvent struct {
	Name string  `json:"name"`
	Ph   string  `json:"ph"`
	Ts   float64 `json:"ts"`
	Tid  int     `json:"tid"`
	Args struct {
		Name string `json:"name"`
		Data struct {
			Heap int64 `json:"jsHeapSizeUsed"`
		} `json:"data"`
	} `json:"args"`
}

// Dist summarizes a series of per-frame values.
type Dist struct {
	Avg float64 `json:"avg"`
	P95 float64 `json:"p95"`
	Max float64 `json:"max"`
}

// ResourceStat is one resource's script time per frame in milliseconds. It is
// wall-clock time spent inside the resource's ticks and event handlers, so a
// blocking native counts. Memory comes from the Lua profiler (detail mode).
type ResourceStat struct {
	Resource string  `json:"resource"`
	AvgMs    float64 `json:"avgMs"`
	P95Ms    float64 `json:"p95Ms"`
	MaxMs    float64 `json:"maxMs"`
	// MemoryKB is the last Lua heap size reported by the profiler.
	MemoryKB    float64 `json:"memoryKb,omitempty"`
	MaxMemoryKB float64 `json:"maxMemoryKb,omitempty"`
}

// Hotspot is a function or event ranked by time.
type Hotspot struct {
	Kind     string `json:"kind"` // function, event or tick
	Resource string `json:"resource"`
	Name     string `json:"name"`
	// Source is the runtime script path as the profiler saw it; File is the
	// workspace-relative path when it could be mapped.
	Source string  `json:"source,omitempty"`
	File   string  `json:"file,omitempty"`
	Line   int     `json:"line,omitempty"`
	Calls  int     `json:"calls"`
	SelfMs float64 `json:"selfMs"`
	// TotalMs includes the time of nested calls.
	TotalMs float64 `json:"totalMs"`
}

// Profile is the digest of one recording.
type Profile struct {
	Frames     int
	DurationMs float64
	FrameMs    Dist
	Resources  []ResourceStat
	Hotspots   []Hotspot
}

type scope struct {
	name  string
	start float64
	child float64
}

type hotKey struct{ resource, kind, name string }

type hotAcc struct {
	calls       int
	self, total float64
}

// ParseProfile digests a trace without keeping the whole event list.
func ParseProfile(r io.Reader) (*Profile, error) {
	decoder := json.NewDecoder(r)
	if err := expectTraceEvents(decoder); err != nil {
		return nil, err
	}
	var (
		threads   = map[int]string{}
		stacks    = map[int][]scope{}
		frame     = -1
		frameBeg  float64
		frameMs   []float64
		perFrame  = map[string][]float64{}
		memory    = map[string][2]float64{}
		hot       = map[hotKey]*hotAcc{}
		firstTs   = math.Inf(1)
		lastTs    float64
		seenEvent bool
	)
	addFrame := func(resource string, us float64) {
		series := perFrame[resource]
		for len(series) <= frame {
			series = append(series, 0)
		}
		series[frame] += us / 1000
		perFrame[resource] = series
	}
	for decoder.More() {
		var ev traceEvent
		if err := decoder.Decode(&ev); err != nil {
			return nil, fmt.Errorf("malformed trace event: %w", err)
		}
		seenEvent = true
		switch {
		case ev.Ph == "M" && ev.Name == "thread_name":
			threads[ev.Tid] = ev.Args.Name
		case ev.Ph == "I" && ev.Name == "BeginFrame":
			frame++
			frameBeg = ev.Ts
			firstTs = math.Min(firstTs, ev.Ts)
		case ev.Ph == "I" && ev.Name == "ActivateLayerTree":
			if frame >= 0 {
				frameMs = append(frameMs, (ev.Ts-frameBeg)/1000)
			}
			lastTs = math.Max(lastTs, ev.Ts)
		case ev.Ph == "I" && ev.Name == "UpdateCounters":
			if name := threads[ev.Tid]; ev.Tid > threadResource && name != "" {
				kb := float64(ev.Args.Data.Heap) / 1024
				m := memory[name]
				m[0], m[1] = kb, math.Max(m[1], kb)
				memory[name] = m
			}
		case ev.Ph == "B":
			stacks[ev.Tid] = append(stacks[ev.Tid], scope{name: ev.Name, start: ev.Ts})
		case ev.Ph == "E":
			stack := stacks[ev.Tid]
			if len(stack) == 0 {
				continue
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			stacks[ev.Tid] = stack
			total := ev.Ts - top.start
			self := total - top.child
			if len(stack) > 0 {
				stack[len(stack)-1].child += total
			}
			resource, kind, name := classifyScope(ev.Tid, top.name, threads)
			if resource == "" {
				continue
			}
			if kind != "function" && frame >= 0 {
				addFrame(resource, self)
			}
			key := hotKey{resource, kind, name}
			acc := hot[key]
			if acc == nil {
				acc = &hotAcc{}
				hot[key] = acc
			}
			acc.calls++
			acc.self += self / 1000
			acc.total += total / 1000
		}
	}
	if !seenEvent {
		return nil, errors.New("the trace holds no event")
	}
	p := &Profile{Frames: len(frameMs), FrameMs: distOf(frameMs, len(frameMs))}
	if p.Frames == 0 {
		return nil, errors.New("the recording holds no complete frame")
	}
	p.DurationMs = (lastTs - firstTs) / 1000
	for resource, series := range perFrame {
		d := distOf(series, p.Frames)
		stat := ResourceStat{Resource: resource, AvgMs: d.Avg, P95Ms: d.P95, MaxMs: d.Max}
		stat.MemoryKB, stat.MaxMemoryKB = memory[resource][0], memory[resource][1]
		p.Resources = append(p.Resources, stat)
	}
	sort.Slice(p.Resources, func(i, j int) bool {
		if p.Resources[i].AvgMs != p.Resources[j].AvgMs {
			return p.Resources[i].AvgMs > p.Resources[j].AvgMs
		}
		return p.Resources[i].Resource < p.Resources[j].Resource
	})
	for key, acc := range hot {
		h := Hotspot{Kind: key.kind, Resource: key.resource, Name: key.name, Calls: acc.calls, SelfMs: acc.self, TotalMs: acc.total}
		if key.kind == "function" {
			h.Name, h.Source, h.Line = splitFunction(key.name)
		}
		p.Hotspots = append(p.Hotspots, h)
	}
	sort.Slice(p.Hotspots, func(i, j int) bool {
		a, b := p.Hotspots[i], p.Hotspots[j]
		if a.SelfMs != b.SelfMs {
			return a.SelfMs > b.SelfMs
		}
		return a.Resource+a.Name < b.Resource+b.Name
	})
	return p, nil
}

func expectTraceEvents(d *json.Decoder) error {
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return errors.New("the profile is not a JSON object")
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return err
		}
		if key == "traceEvents" {
			if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
				return errors.New("traceEvents is not an array")
			}
			return nil
		}
		var skip json.RawMessage
		if err := d.Decode(&skip); err != nil {
			return err
		}
	}
	return errors.New("the profile has no traceEvents")
}

var resourceScope = regexp.MustCompile(`^(.+) \((tick|event:.+)\)$`)

// classifyScope names the resource a closed scope belongs to.
func classifyScope(tid int, name string, threads map[int]string) (resource, kind, label string) {
	switch {
	case tid == threadResource:
		m := resourceScope.FindStringSubmatch(name)
		if m == nil {
			return "", "", ""
		}
		if m[2] == "tick" {
			return m[1], "tick", "tick"
		}
		return m[1], "event", strings.TrimPrefix(m[2], "event:")
	case tid > threadResource && threads[tid] != "":
		return threads[tid], "function", name
	}
	return "", "", ""
}

// splitFunction splits "name (source:line)" as written by the Lua profiler.
func splitFunction(scopeName string) (name, source string, line int) {
	open := strings.LastIndex(scopeName, " (")
	if open < 0 || !strings.HasSuffix(scopeName, ")") {
		return scopeName, "", 0
	}
	name, inner := scopeName[:open], scopeName[open+2:len(scopeName)-1]
	if colon := strings.LastIndex(inner, ":"); colon >= 0 {
		if n, err := strconv.Atoi(inner[colon+1:]); err == nil {
			return name, inner[:colon], n
		}
	}
	return name, inner, 0
}

// distOf pads with zeros up to frames: a resource that did not run in a frame
// cost nothing in it.
func distOf(values []float64, frames int) Dist {
	if frames == 0 {
		return Dist{}
	}
	all := make([]float64, frames)
	copy(all, values)
	sum := 0.0
	for _, v := range all {
		sum += v
	}
	sort.Float64s(all)
	index := max(int(math.Ceil(float64(frames)*0.95))-1, 0)
	return Dist{Avg: sum / float64(frames), P95: all[index], Max: all[frames-1]}
}

// parseProfileBytes is ParseProfile for in-memory data.
func parseProfileBytes(data []byte) (*Profile, error) {
	return ParseProfile(bytes.NewReader(data))
}
