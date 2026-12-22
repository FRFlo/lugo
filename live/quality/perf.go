package quality

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	maxProfileBytes  = 128 << 20
	chunkBytes       = 512 << 10
	frameGrace       = 2 * time.Second
	clientFetchTries = 40
)

var (
	resourceName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	baselineName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// ClientFrames is what the companion measured inside the game.
type ClientFrames struct {
	Frames      int     `json:"frames"`
	FPS         float64 `json:"fps"`
	FrameMs     Dist    `json:"frameMs"`
	LuaMemoryKB float64 `json:"luaMemoryKb"`
}

// Measurement is one recording of one side.
type Measurement struct {
	Side      string         `json:"side"`
	Seconds   int            `json:"seconds"`
	Detail    bool           `json:"detail"`
	Frames    int            `json:"frames"`
	FrameMs   Dist           `json:"frameMs"`
	Resources []ResourceStat `json:"resources"`
	Client    *ClientFrames  `json:"clientFrames,omitempty"`
	Notes     []string       `json:"notes,omitempty"`
}

// perf runs profiler recordings on either side. One at a time: the profiler is
// a single global recorder.
type perf struct {
	env   *live.Env
	sleep func(context.Context, time.Duration) error
	http  *http.Client

	mu       sync.Mutex
	lastView map[string][32]byte
}

func newPerf(env *live.Env) *perf {
	return &perf{env: env, sleep: sleep, http: &http.Client{Timeout: 30 * time.Second}, lastView: map[string][32]byte{}}
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type recordArgs struct {
	side     string
	client   string
	seconds  int
	detail   bool
	resource string
}

func (a recordArgs) validate() error {
	if a.side != "server" && a.side != "client" {
		return live.Errorf(live.CodeInvalid, "side must be server or client")
	}
	if a.seconds < 1 || a.seconds > 60 {
		return live.Errorf(live.CodeInvalid, "seconds must be between 1 and 60")
	}
	if a.resource != "" && a.resource != "*" && !resourceName.MatchString(a.resource) {
		return live.Errorf(live.CodeInvalid, "resource %q is not a valid resource name", a.resource)
	}
	return nil
}

// target is the argument of "profiler resource": a name or every resource.
func (a recordArgs) target() string {
	if a.resource == "" {
		return "*"
	}
	return a.resource
}

func (p *perf) command(ctx context.Context, a recordArgs, command string) error {
	if a.side == "server" {
		return p.env.CallAs(ctx, "server.command", map[string]string{"command": command}, nil)
	}
	return p.env.CallAs(ctx, "game.command", map[string]string{"client": a.client, "command": command}, nil)
}

// record starts the profiler, waits, stops it and returns the digest.
func (p *perf) record(ctx context.Context, a recordArgs) (*Measurement, *Profile, error) {
	if err := a.validate(); err != nil {
		return nil, nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	start, stop := "profiler record start", "profiler record stop"
	if a.detail {
		start, stop = fmt.Sprintf("profiler resource %s -1", a.target()), "profiler resource stop"
	}
	var target struct{ File, Path string }
	var client *live.ClientConfig
	if a.side == "server" {
		if err := p.env.Companion.Server(ctx, "quality.profile_target", struct{}{}, &target); err != nil {
			return nil, nil, err
		}
	} else {
		var err error
		if client, err = p.env.Config.Client(a.client); err != nil {
			return nil, nil, err
		}
		a.client = client.Name
	}
	if err := p.command(ctx, a, start); err != nil {
		return nil, nil, err
	}
	// The recording must end even when the caller gives up.
	stopped := false
	stopRecording := func() error {
		stopped = true
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return p.command(cleanup, a, stop)
	}
	defer func() {
		if !stopped {
			_ = stopRecording()
		}
	}()

	m := &Measurement{Side: a.side, Seconds: a.seconds, Detail: a.detail}
	frames := make(chan error, 1)
	if a.side == "client" {
		go func() {
			m.Client = new(ClientFrames)
			callCtx, cancel := context.WithTimeout(ctx, time.Duration(a.seconds+15)*time.Second)
			defer cancel()
			frames <- p.env.Companion.Client(callCtx, a.client, "quality.frames", map[string]int{"seconds": a.seconds}, m.Client)
		}()
	}
	if err := p.sleep(ctx, time.Duration(a.seconds)*time.Second); err != nil {
		return nil, nil, err
	}
	if err := stopRecording(); err != nil {
		return nil, nil, err
	}
	if a.side == "client" {
		if err := <-frames; err != nil {
			m.Client = nil
			m.Notes = append(m.Notes, "client frame pacing is unavailable: "+live.AsError(err).Message)
		}
	}
	// A recording that stops on the next tick may still be writing events.
	if err := p.sleep(ctx, 500*time.Millisecond); err != nil {
		return nil, nil, err
	}
	var profile *Profile
	var err error
	if a.side == "server" {
		profile, err = p.readServerProfile(ctx, a, target.File, target.Path, m)
	} else {
		profile, err = p.readClientProfile(ctx, a, client)
	}
	if err != nil {
		return nil, nil, err
	}
	m.Frames, m.FrameMs = profile.Frames, profile.FrameMs
	for _, stat := range profile.Resources {
		if a.resource == "" || a.resource == "*" || stat.Resource == a.resource {
			m.Resources = append(m.Resources, stat)
		}
	}
	return m, profile, nil
}

// readServerProfile asks the server to write the trace next to the companion
// and reads it back through the companion: the server may be remote.
func (p *perf) readServerProfile(ctx context.Context, a recordArgs, file, path string, m *Measurement) (*Profile, error) {
	if strings.ContainsAny(path, "\"\r\n;") {
		return nil, live.Errorf(live.CodeUnsupported, "the companion resource path contains characters the console cannot take safely")
	}
	if err := p.command(ctx, a, `profiler saveJSON "`+path+`"`); err != nil {
		return nil, err
	}
	size, err := p.waitStable(ctx, file)
	if err != nil {
		return nil, err
	}
	if size > maxProfileBytes {
		return nil, live.Errorf(live.CodeInvalid, "the profile is %d MiB, above the %d MiB limit", size>>20, maxProfileBytes>>20).WithHint("Record fewer seconds or filter on one resource.")
	}
	profile, err := ParseProfile(&chunkReader{ctx: ctx, call: func(offset int64) (chunk, error) {
		var c chunk
		err := p.env.Companion.Server(ctx, "quality.profile_read", map[string]any{"file": file, "offset": offset, "length": chunkBytes}, &c)
		return c, err
	}})
	var released struct{ Removed bool }
	if rerr := p.env.Companion.Server(context.WithoutCancel(ctx), "quality.profile_release", map[string]string{"file": file}, &released); rerr != nil || !released.Removed {
		m.Notes = append(m.Notes, "the profile file "+file+" could not be removed from the lugo_companion resource directory")
	}
	if err != nil {
		return nil, wrapProfileError(err)
	}
	return profile, nil
}

func wrapProfileError(err error) error {
	var liveErr *live.Error
	if errors.As(err, &liveErr) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return live.Errorf(live.CodeFailed, "the profiler output could not be read: %v", err)
}

// waitStable waits until the file exists and stops growing. FXServer writes it
// from a detached thread and prints nothing we can observe reliably.
func (p *perf) waitStable(ctx context.Context, file string) (int64, error) {
	var last int64 = -1
	for range 60 {
		var stat struct {
			Exists bool
			Size   int64
		}
		if err := p.env.Companion.Server(ctx, "quality.profile_stat", map[string]string{"file": file}, &stat); err != nil {
			return 0, err
		}
		if stat.Exists && stat.Size > 0 && stat.Size == last {
			return stat.Size, nil
		}
		last = stat.Size
		if err := p.sleep(ctx, 700*time.Millisecond); err != nil {
			return 0, err
		}
	}
	return 0, live.Errorf(live.CodeUnsupported, "the server did not write the profile file %s inside the lugo_companion resource directory: this FXServer may refuse the path given to profiler saveJSON, or the directory is not writable by it", file)
}

type chunk struct {
	Data string
	Next int64
	Size int64
	Done bool
}

// chunkReader presents the companion's chunks as one stream.
type chunkReader struct {
	ctx    context.Context
	call   func(offset int64) (chunk, error)
	offset int64
	buf    []byte
	done   bool
}

func (r *chunkReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		if r.done {
			return 0, io.EOF
		}
		if err := r.ctx.Err(); err != nil {
			return 0, err
		}
		c, err := r.call(r.offset)
		if err != nil {
			return 0, err
		}
		if c.Next <= r.offset && !c.Done {
			return 0, errors.New("the companion returned no data")
		}
		r.buf, r.offset, r.done = []byte(c.Data), c.Next, c.Done
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

// readClientProfile triggers "profiler view", which stores the trace in the
// game's DevCon HTTP server, and downloads it from there. The client's own
// saveJSON writes below the game's citizen directory, out of reach of every
// resource.
func (p *perf) readClientProfile(ctx context.Context, a recordArgs, client *live.ClientConfig) (*Profile, error) {
	if err := p.command(ctx, a, "profiler view"); err != nil {
		return nil, err
	}
	// DevCon dereferences its stored profile without checking that one exists:
	// never ask before the view command had time to build it.
	if err := p.sleep(ctx, frameGrace); err != nil {
		return nil, err
	}
	url := "http://" + client.ConsoleAddress + "/profileData.json"
	var err error
	for range clientFetchTries {
		var body []byte
		body, err = p.fetch(ctx, url)
		if err == nil {
			sum := sha256.Sum256(body)
			if sum != p.lastView[client.Name] {
				p.lastView[client.Name] = sum
				return ParseProfile(bytes.NewReader(body))
			}
		}
		if err := p.sleep(ctx, 500*time.Millisecond); err != nil {
			return nil, err
		}
	}
	if err != nil {
		return nil, live.Errorf(live.CodeUnsupported, "the client profile is not reachable at %s (%v): the game may run on another computer, expose its console port with a tunnel and set consoleAddress", url, err)
	}
	return nil, live.Errorf(live.CodeTimeout, "the client still serves the previous profile: the new recording was not published")
}

func (p *perf) fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProfileBytes+1))
	if err == nil && len(body) > maxProfileBytes {
		err = errors.New("the profile is too large")
	}
	return body, err
}

// Baseline is a saved reference: several runs, so that compare can estimate
// the noise of the baseline itself.
type Baseline struct {
	Name     string        `json:"name"`
	Side     string        `json:"side"`
	Client   string        `json:"client,omitempty"`
	Resource string        `json:"resource,omitempty"`
	Detail   bool          `json:"detail"`
	Seconds  int           `json:"seconds"`
	Created  time.Time     `json:"created"`
	Runs     []Measurement `json:"runs"`
}

func (p *perf) runs(ctx context.Context, a recordArgs, count int) ([]Measurement, error) {
	runs := make([]Measurement, 0, count)
	for range count {
		m, _, err := p.record(ctx, a)
		if err != nil {
			return nil, err
		}
		runs = append(runs, *m)
	}
	return runs, nil
}

func (p *perf) saveBaseline(b Baseline) (string, error) {
	path, err := p.env.Artifact("perf", b.Name+".json")
	if err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(b, "", " ")
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, data, 0o600)
}

func (p *perf) loadBaseline(name string) (*Baseline, error) {
	path, err := p.env.Artifact("perf", name+".json")
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, live.Errorf(live.CodeNotFound, "no baseline named %q", name).WithHint("Create it with perf.baseline first.")
	}
	if err != nil {
		return nil, err
	}
	var b Baseline
	if err := json.Unmarshal(data, &b); err != nil || len(b.Runs) == 0 {
		return nil, live.Errorf(live.CodeFailed, "baseline %q is unreadable", name)
	}
	return &b, nil
}

// series extracts one metric per run; a resource absent from a run cost 0.
type extractor func(m Measurement) float64

func perResource(name string, pick func(ResourceStat) float64) extractor {
	return func(m Measurement) float64 {
		for _, s := range m.Resources {
			if s.Resource == name {
				return pick(s)
			}
		}
		return 0
	}
}

func values(runs []Measurement, get extractor) []float64 {
	out := make([]float64, len(runs))
	for i, m := range runs {
		out[i] = get(m)
	}
	return out
}

// memoryAbsoluteKB keeps allocator jitter from being reported as a change.
const memoryAbsoluteKB = 256

// compareRuns builds the metrics of a comparison: script time per resource,
// and the frame time of the side.
func compareRuns(base, now []Measurement, t thresholds) []Metric {
	names := map[string]bool{}
	for _, m := range append(append([]Measurement(nil), base...), now...) {
		for _, s := range m.Resources {
			names[s.Resource] = true
		}
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	var metrics []Metric
	detail := base[0].Detail && now[0].Detail
	for _, n := range sorted {
		metrics = append(metrics, judge(n, "ms/frame", values(base, perResource(n, func(s ResourceStat) float64 { return s.AvgMs })), values(now, perResource(n, func(s ResourceStat) float64 { return s.AvgMs })), t))
		if detail {
			get := perResource(n, func(s ResourceStat) float64 { return s.MaxMemoryKB })
			metrics = append(metrics, judge(n+" memory", "KB", values(base, get), values(now, get), thresholds{t.RelativePercent, memoryAbsoluteKB}))
		}
	}
	frame := func(m Measurement) float64 {
		if m.Client != nil {
			return m.Client.FrameMs.Avg
		}
		return m.FrameMs.Avg
	}
	return append(metrics, judge("frame time", "ms", values(base, frame), values(now, frame), t))
}

func verdictRank(v string) int {
	switch v {
	case verdictRegression:
		return 0
	case verdictInconclusive:
		return 1
	case verdictImprovement:
		return 2
	}
	return 3
}

func sortMetrics(metrics []Metric) {
	sort.SliceStable(metrics, func(i, j int) bool {
		a, b := metrics[i], metrics[j]
		if verdictRank(a.Verdict) != verdictRank(b.Verdict) {
			return verdictRank(a.Verdict) < verdictRank(b.Verdict)
		}
		return abs(a.Delta) > abs(b.Delta)
	})
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func topResources(stats []ResourceStat, limit int) []ResourceStat {
	if len(stats) > limit {
		return stats[:limit]
	}
	return stats
}

func noiseNote(runs int) string {
	return fmt.Sprintf("each figure comes from %d runs; a run records the profiler for the requested seconds and ms/frame is wall-clock script time, so it moves with player activity and server load", runs)
}
