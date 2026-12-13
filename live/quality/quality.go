// Package quality measures performance, probes the server with hostile input
// and degrades the network between the game and the development server.
package quality

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/FRFlo/lugo/live"
)

// Register adds perf.*, abuse.* and network.*. Nothing connects here: every
// action reaches the server or the game when it is called.
func Register(env *live.Env) error {
	p := newPerf(env)
	a := newAbuse(env)
	n := newNetwork(env)
	env.Registry.Add(p.actions()...)
	env.Registry.Add(a.actions()...)
	env.Registry.Add(n.actions()...)
	return nil
}

const sideProperty = `"side":{"type":"string","enum":["server","client"],"description":"server (default) or client. The client is the declared tester running the game."},
  "client":{"type":"string","description":"Declared client name; the first one when omitted. Only used with side client."}`

func schema(properties string, required ...string) json.RawMessage {
	req := ""
	if len(required) > 0 {
		data, _ := json.Marshal(required)
		req = `,"required":` + string(data)
	}
	return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` + properties + `}` + req + `}`)
}

type perfArgs struct {
	Side     string `json:"side"`
	Client   string `json:"client"`
	Seconds  int    `json:"seconds"`
	Resource string `json:"resource"`
	Detail   bool   `json:"detail"`
	Limit    int    `json:"limit"`
}

func (a perfArgs) record() recordArgs {
	r := recordArgs{side: a.Side, client: a.Client, seconds: a.Seconds, detail: a.Detail, resource: a.Resource}
	if r.side == "" {
		r.side = "server"
	}
	if r.seconds == 0 {
		r.seconds = 10
	}
	return r
}

func limitOf(v, fallback int) int {
	if v <= 0 {
		return fallback
	}
	return min(v, 200)
}

func (p *perf) actions() []live.Action {
	return []live.Action{
		{
			Name:    "perf.measure",
			Timeout: 5 * time.Minute,
			Input: schema(sideProperty + `,
  "seconds":{"type":"integer","minimum":1,"maximum":60,"description":"Recording length. Default 10."},
  "resource":{"type":"string","description":"Only report this resource. With detail it is also the only one profiled."},
  "detail":{"type":"boolean","description":"Profile Lua functions to get memory too. Much slower: the figures are inflated by instrumentation."},
  "limit":{"type":"integer","minimum":1,"maximum":200,"description":"Resources returned, slowest first. Default 30."}`),
			Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
				var args perfArgs
				if err := live.Decode(raw, &args); err != nil {
					return nil, err
				}
				m, _, err := p.record(ctx, args.record())
				if err != nil {
					return nil, err
				}
				m.Resources = topResources(m.Resources, limitOf(args.Limit, 30))
				m.Notes = append(m.Notes, noiseNote(1))
				return m, nil
			},
		},
		{
			Name:    "perf.baseline",
			Timeout: 20 * time.Minute,
			Input: schema(sideProperty+`,
  "name":{"type":"string","pattern":"^[A-Za-z0-9_-]{1,64}$","description":"Baseline name; an existing one is replaced."},
  "seconds":{"type":"integer","minimum":1,"maximum":60,"description":"Length of each run. Default 10."},
  "runs":{"type":"integer","minimum":2,"maximum":5,"description":"Repeated runs, used to estimate noise. Default 3."},
  "resource":{"type":"string","description":"Only record this resource."},
  "detail":{"type":"boolean","description":"Also record Lua memory; slower."}`, "name"),
			Run: p.baseline,
		},
		{
			Name:    "perf.compare",
			Timeout: 20 * time.Minute,
			Input: schema(`"name":{"type":"string","description":"Baseline created by perf.baseline."},
  "runs":{"type":"integer","minimum":2,"maximum":5,"description":"Repeated runs now. Default 3."},
  "seconds":{"type":"integer","minimum":1,"maximum":60,"description":"Length of each run; the baseline's by default."},
  "relativePercent":{"type":"number","minimum":0,"description":"Smallest relative change reported. Default 20."},
  "absoluteMs":{"type":"number","minimum":0,"description":"Smallest absolute change in ms per frame reported. Default 0.05."}`, "name"),
			Run: p.compare,
		},
		{
			Name:    "perf.hotspots",
			Timeout: 5 * time.Minute,
			Input: schema(sideProperty+`,
  "resource":{"type":"string","description":"Resource to profile, or * for all (heavy). Required."},
  "seconds":{"type":"integer","minimum":1,"maximum":60,"description":"Recording length. Default 10."},
  "kind":{"type":"string","enum":["function","event","tick"],"description":"Only this kind of hotspot."},
  "limit":{"type":"integer","minimum":1,"maximum":200,"description":"Entries returned. Default 20."}`, "resource"),
			Run: p.hotspots,
		},
	}
}

type baselineArgs struct {
	perfArgs
	Name string `json:"name"`
	Runs int    `json:"runs"`
}

func runsOf(n int) (int, error) {
	if n == 0 {
		return 3, nil
	}
	if n < 2 || n > 5 {
		return 0, live.Errorf(live.CodeInvalid, "runs must be between 2 and 5")
	}
	return n, nil
}

func (p *perf) baseline(ctx context.Context, raw json.RawMessage) (any, error) {
	var args baselineArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	if !baselineName.MatchString(args.Name) {
		return nil, live.Errorf(live.CodeInvalid, "name must be 1 to 64 letters, digits, - or _")
	}
	runs, err := runsOf(args.Runs)
	if err != nil {
		return nil, err
	}
	rec := args.record()
	measured, err := p.runs(ctx, rec, runs)
	if err != nil {
		return nil, err
	}
	b := Baseline{Name: args.Name, Side: rec.side, Client: rec.client, Resource: rec.resource, Detail: rec.detail, Seconds: rec.seconds, Created: time.Now().UTC(), Runs: measured}
	path, err := p.saveBaseline(b)
	if err != nil {
		return nil, err
	}
	// Comparing the baseline with itself shows how noisy the setup is.
	slowest := topResources(measured[len(measured)-1].Resources, 10)
	return map[string]any{"name": b.Name, "path": path, "runs": len(measured), "seconds": rec.seconds, "side": rec.side, "slowest": slowest, "notes": []string{noiseNote(len(measured))}}, nil
}

type compareArgs struct {
	Name            string   `json:"name"`
	Runs            int      `json:"runs"`
	Seconds         int      `json:"seconds"`
	RelativePercent *float64 `json:"relativePercent"`
	AbsoluteMs      *float64 `json:"absoluteMs"`
}

func (p *perf) compare(ctx context.Context, raw json.RawMessage) (any, error) {
	var args compareArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	runs, err := runsOf(args.Runs)
	if err != nil {
		return nil, err
	}
	b, err := p.loadBaseline(args.Name)
	if err != nil {
		return nil, err
	}
	t := thresholds{RelativePercent: 20, Absolute: 0.05}
	if args.RelativePercent != nil {
		t.RelativePercent = *args.RelativePercent
	}
	if args.AbsoluteMs != nil {
		t.Absolute = *args.AbsoluteMs
	}
	rec := recordArgs{side: b.Side, client: b.Client, seconds: b.Seconds, detail: b.Detail, resource: b.Resource}
	if args.Seconds != 0 {
		rec.seconds = args.Seconds
	}
	now, err := p.runs(ctx, rec, runs)
	if err != nil {
		return nil, err
	}
	metrics := compareRuns(b.Runs, now, t)
	sortMetrics(metrics)
	unchanged := 0
	shown := metrics[:0:0]
	for _, m := range metrics {
		if m.Verdict == verdictUnchanged {
			unchanged++
			continue
		}
		shown = append(shown, m)
	}
	notes := []string{noiseNote(runs), "a difference is only called a regression or an improvement when it exceeds the spread between runs on both sides; otherwise the verdict is inconclusive"}
	return map[string]any{
		"baseline": b.Name, "side": b.Side, "verdict": overall(metrics), "baselineRuns": len(b.Runs), "runs": runs,
		"thresholds": map[string]float64{"relativePercent": t.RelativePercent, "absolute": t.Absolute},
		"metrics":    shown, "unchangedMetrics": unchanged, "notes": notes,
	}, nil
}

type hotspotArgs struct {
	perfArgs
	Kind string `json:"kind"`
}

func (p *perf) hotspots(ctx context.Context, raw json.RawMessage) (any, error) {
	var args hotspotArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	if args.Resource == "" {
		return nil, live.Errorf(live.CodeInvalid, "resource is required: a resource name, or * for all")
	}
	rec := args.record()
	rec.detail = true
	m, profile, err := p.record(ctx, rec)
	if err != nil {
		return nil, err
	}
	var spots []Hotspot
	for _, h := range profile.Hotspots {
		if (rec.resource != "*" && h.Resource != rec.resource) || (args.Kind != "" && h.Kind != args.Kind) {
			continue
		}
		if h.Source != "" && p.env.Workspace != nil {
			h.File = p.env.Workspace.Resolve(h.Source)
		}
		spots = append(spots, h)
	}
	sort.SliceStable(spots, func(i, j int) bool { return spots[i].SelfMs > spots[j].SelfMs })
	if limit := limitOf(args.Limit, 20); len(spots) > limit {
		spots = spots[:limit]
	}
	notes := append(m.Notes, "function timings include the profiler's own instrumentation overhead: compare entries with each other, not with perf.measure figures", "only Lua resources report functions; JavaScript and C# resources show events and ticks only")
	return map[string]any{"side": m.Side, "seconds": m.Seconds, "frames": m.Frames, "hotspots": spots, "notes": notes}, nil
}
