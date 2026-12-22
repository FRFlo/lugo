package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	maxWatches    = 8
	minIntervalMs = 200
	maxIntervalMs = 3_600_000
	maxDurationMs = 24 * 3_600_000
	// sampleTimeoutMs bounds one sample, whatever the interval.
	sampleTimeoutMs = 2000
	maxShownValue   = 300
)

var watchName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

type watches struct {
	r    *runner
	mu   sync.Mutex
	list map[string]*watcher
}

func newWatches(r *runner) *watches { return &watches{r: r, list: map[string]*watcher{}} }

// watcher evaluates one expression on a timer and reports its changes.
type watcher struct {
	name     string
	t        target
	req      request
	interval time.Duration
	started  time.Time
	until    time.Time
	cancel   context.CancelFunc

	mu      sync.Mutex
	checks  int
	changes int
	// last identifies the latest observation; unreachable has its own value so
	// that a target that stays down is reported once.
	last   string
	values json.RawMessage
	state  string
}

const unreachable = "unreachable"

type watchArgs struct {
	place
	codeInput
	Name       string `json:"name"`
	Code       string `json:"code"`
	IntervalMs int    `json:"intervalMs,omitempty"`
	DurationMs int    `json:"durationMs,omitempty"`
}

func (w *watches) watchAction() live.Action {
	return live.Action{
		Name: "eval.watch", Input: json.RawMessage(watchSchema), Timeout: -1,
		Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a watchArgs
			if err := live.Decode(raw, &a); err != nil {
				return nil, err
			}
			t, err := a.resolve(w.r.env, false)
			if err != nil {
				return nil, err
			}
			if err := a.validate(); err != nil {
				return nil, err
			}
			if !watchName.MatchString(a.Name) || a.Code == "" || len(a.Code) > maxCode {
				return nil, live.Errorf(live.CodeInvalid, "name must be 1 to 32 letters, digits, _ or - and code must hold 1 to %d bytes", maxCode)
			}
			if a.IntervalMs == 0 {
				a.IntervalMs = 1000
			}
			if a.IntervalMs < minIntervalMs || a.IntervalMs > maxIntervalMs || a.DurationMs < 0 || a.DurationMs > maxDurationMs {
				return nil, live.Errorf(live.CodeInvalid, "intervalMs must be %d to %d and durationMs at most %d", minIntervalMs, maxIntervalMs, maxDurationMs)
			}
			a.TimeoutMs = min(a.TimeoutMs, sampleTimeoutMs)
			return w.start(ctx, t, &a)
		},
	}
}

// WatchStarted is the answer of eval.watch: the first observation.
type WatchStarted struct {
	Name       string          `json:"name"`
	IntervalMs int             `json:"intervalMs"`
	DurationMs int             `json:"durationMs,omitempty"`
	First      json.RawMessage `json:"first"`
}

func (w *watches) start(ctx context.Context, t target, a *watchArgs) (any, error) {
	started := time.Now()
	req := a.request(t, a.Code)
	wt := &watcher{name: a.Name, t: t, req: req, interval: time.Duration(a.IntervalMs) * time.Millisecond, started: started}
	w.mu.Lock()
	if _, exists := w.list[a.Name]; exists || len(w.list) >= maxWatches {
		w.mu.Unlock()
		return nil, live.Errorf(live.CodeInvalid, "a watch named %s exists, or %d watches already run", a.Name, maxWatches).WithHint("Call eval.watches, then eval.unwatch.")
	}
	runCtx, cancel := context.WithCancel(w.r.env.Context)
	if a.DurationMs > 0 {
		wt.until = started.Add(time.Duration(a.DurationMs) * time.Millisecond)
		runCtx, cancel = context.WithDeadline(w.r.env.Context, wt.until)
	}
	wt.cancel = cancel
	w.list[a.Name] = wt
	w.mu.Unlock()

	// The first sample proves the expression works before anything runs unattended.
	out, err := w.r.call(ctx, t, req)
	if err == nil && !out.OK {
		err = live.Errorf(live.CodeFailed, "the expression failed: %s", out.Error.Message).WithHint("Fix it with eval.lua first: the watch was not started.")
	}
	if err == nil && runCtx.Err() != nil {
		err = live.Errorf(live.CodeStopped, "the watch was stopped before it started")
	}
	if err != nil {
		cancel()
		w.mu.Lock()
		delete(w.list, a.Name)
		w.mu.Unlock()
		w.r.record("eval.watch", t, a.Name+": "+a.Code, a.Session, started, out, err)
		return nil, err
	}
	wt.observe(w.r.env, out, nil)
	w.r.record("eval.watch", t, a.Name+": "+a.Code, a.Session, started, out, nil)
	go w.run(runCtx, wt)
	return &WatchStarted{Name: a.Name, IntervalMs: a.IntervalMs, DurationMs: a.DurationMs, First: out.Values}, nil
}

func (w *watches) run(ctx context.Context, wt *watcher) {
	defer func() {
		wt.cancel()
		w.mu.Lock()
		if w.list[wt.name] == wt {
			delete(w.list, wt.name)
		}
		w.mu.Unlock()
	}()
	ticker := time.NewTicker(wt.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			out, err := w.r.call(ctx, wt.t, wt.req)
			if ctx.Err() != nil {
				return
			}
			wt.observe(w.r.env, out, err)
		}
	}
}

// observe records the sample when it differs from the previous one. A target
// that is down is reported once when it goes down, and again on its return as a
// new value.
func (wt *watcher) observe(env *live.Env, out *Outcome, err error) {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	wt.checks++
	entry := live.Entry{Source: live.SourceServer, Kind: live.KindState, Client: wt.t.client, Resource: wt.t.resource, Name: "watch:" + wt.name}
	if wt.t.side == "client" {
		entry.Source = live.SourceClient
	}
	var key string
	var data map[string]any
	switch {
	case err != nil:
		if wt.last == unreachable {
			return
		}
		key, wt.state = unreachable, "unreachable: "+live.AsError(err).Message
		entry.Text = fmt.Sprintf("%s: %s", wt.name, wt.state)
		data = map[string]any{"error": err.Error()}
	case !out.OK:
		key, wt.state = "error:"+out.Error.Kind+out.Error.Message, out.Error.Kind+": "+out.Error.Message
		entry.Text = fmt.Sprintf("%s: %s", wt.name, wt.state)
		data = map[string]any{"error": out.Error}
	default:
		key, wt.state = "ok:"+string(out.Values), ""
		entry.Text = fmt.Sprintf("%s = %s", wt.name, shorten(string(out.Values)))
		data = map[string]any{"values": out.Values, "previous": wt.values}
	}
	if key == wt.last {
		return
	}
	wt.last = key
	if out != nil && out.OK && err == nil {
		wt.values = out.Values
	}
	wt.changes++
	data["check"] = wt.checks
	entry.Data, _ = json.Marshal(data)
	env.Timeline.Append(entry)
}

// shorten shows a JSON array of values without its brackets.
func shorten(values string) string {
	values = strings.TrimSuffix(strings.TrimPrefix(values, "["), "]")
	if len(values) > maxShownValue {
		return values[:maxShownValue] + "..."
	}
	return values
}

func (w *watches) stopAll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, wt := range w.list {
		wt.cancel()
	}
}

type unwatchArgs struct {
	Name string `json:"name"`
}

// Unwatched is the answer of eval.unwatch.
type Unwatched struct {
	Name    string `json:"name"`
	Checks  int    `json:"checks"`
	Changes int    `json:"changes"`
}

func (w *watches) unwatchAction() live.Action {
	return live.Action{
		Name: "eval.unwatch", Input: json.RawMessage(unwatchSchema),
		Run: func(_ context.Context, raw json.RawMessage) (any, error) {
			var a unwatchArgs
			if err := live.Decode(raw, &a); err != nil {
				return nil, err
			}
			w.mu.Lock()
			wt, ok := w.list[a.Name]
			delete(w.list, a.Name)
			w.mu.Unlock()
			if !ok {
				return nil, live.Errorf(live.CodeNotFound, "no watch named %s", a.Name).WithHint("eval.watches lists the running watches.")
			}
			wt.cancel()
			wt.mu.Lock()
			defer wt.mu.Unlock()
			return &Unwatched{Name: wt.name, Checks: wt.checks, Changes: wt.changes}, nil
		},
	}
}

// WatchInfo describes one running watch.
type WatchInfo struct {
	Name       string          `json:"name"`
	Side       string          `json:"side"`
	Client     string          `json:"client,omitempty"`
	Resource   string          `json:"resource"`
	Code       string          `json:"code"`
	IntervalMs int64           `json:"intervalMs"`
	Checks     int             `json:"checks"`
	Changes    int             `json:"changes"`
	Values     json.RawMessage `json:"values,omitempty"`
	State      string          `json:"state,omitempty"`
	Started    time.Time       `json:"started"`
	Until      *time.Time      `json:"until,omitempty"`
}

func (w *watches) watchesAction() live.Action {
	return live.Action{
		Name: "eval.watches", Input: json.RawMessage(noArgsSchema), ReadOnly: true,
		Run: func(context.Context, json.RawMessage) (any, error) {
			w.mu.Lock()
			infos := make([]WatchInfo, 0, len(w.list))
			for _, wt := range w.list {
				wt.mu.Lock()
				info := WatchInfo{Name: wt.name, Side: wt.t.side, Client: wt.t.client, Resource: wt.t.resource, Code: firstRunes(wt.req.Code, recordedCode),
					IntervalMs: wt.interval.Milliseconds(), Checks: wt.checks, Changes: wt.changes, Values: wt.values, State: wt.state, Started: wt.started}
				if !wt.until.IsZero() {
					info.Until = &wt.until
				}
				wt.mu.Unlock()
				infos = append(infos, info)
			}
			w.mu.Unlock()
			slices.SortFunc(infos, func(a, b WatchInfo) int { return strings.Compare(a.Name, b.Name) })
			return map[string]any{"watches": infos}, nil
		},
	}
}
