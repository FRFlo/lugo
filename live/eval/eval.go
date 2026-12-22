// Package eval runs code, watches values, probes functions and patches them
// inside the server and the game client of a development server.
//
// Everything goes through one companion method, eval.run. Lugo ships the Lua
// engine (engine.lua) with the first call after the companion starts. Another
// resource is reached through the trace file it loads (lugo:trace:eval), and
// probes, patches and inspections are small Lua helpers sent as code through
// that same method.
package eval

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FRFlo/lugo/live"
)

//go:embed engine.lua
var engineSource string

// engineVersion is E.version of engine.lua: a companion with another engine
// asks for this one again.
const engineVersion = 1

const (
	companionResource = "lugo_companion"
	maxCode           = 100_000
	maxArgs           = 64
	defaultTimeoutMs  = 5000
	maxTimeoutMs      = 100_000
	// margin covers the HTTP round trip and the Lua scheduler around the code's own deadline.
	margin = 5 * time.Second
	// recordedCode is how much of the code the timeline keeps.
	recordedCode = 200
)

var (
	namePattern     = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
	sessionPattern  = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,32}$`)
	errEngineNeeded = "engine_missing"
)

// target says where code runs, after the arguments were checked.
type target struct {
	side     string
	client   string // declared client name, client side only
	resource string
}

// place is embedded in the arguments of every action.
type place struct {
	Side     string `json:"side,omitempty"`
	Client   string `json:"client,omitempty"`
	Resource string `json:"resource,omitempty"`
}

func (p place) resolve(env *live.Env, needResource bool) (target, error) {
	t := target{side: p.Side, resource: p.Resource}
	switch t.side {
	case "":
		t.side = "server"
	case "server", "client":
	default:
		return t, live.Errorf(live.CodeInvalid, "side must be server or client")
	}
	if t.resource == "" {
		if needResource {
			return t, live.Errorf(live.CodeInvalid, "resource is required")
		}
		t.resource = companionResource
	}
	if !namePattern.MatchString(t.resource) {
		return t, live.Errorf(live.CodeInvalid, "resource is not a valid resource name")
	}
	if t.side == "server" {
		if p.Client != "" {
			return t, live.Errorf(live.CodeInvalid, "client only applies to side client")
		}
		return t, nil
	}
	client, err := env.Config.Client(p.Client)
	if err != nil {
		return t, err
	}
	t.client = client.Name
	return t, nil
}

// request is the parameter object of eval.run.
type request struct {
	Resource  string            `json:"resource"`
	Code      string            `json:"code"`
	Args      []json.RawMessage `json:"args,omitempty"`
	Session   string            `json:"session,omitempty"`
	Reset     bool              `json:"reset,omitempty"`
	TimeoutMs int               `json:"timeoutMs"`
	// Chunk names the code in messages: "=eval" by default, "@path" for a file.
	Chunk   string `json:"chunk,omitempty"`
	File    bool   `json:"file,omitempty"`
	Version int    `json:"version"`
	Engine  string `json:"engine,omitempty"`
}

// codeInput is what eval.lua, eval.watch and eval.file share.
type codeInput struct {
	Args      []json.RawMessage `json:"args,omitempty"`
	Session   string            `json:"session,omitempty"`
	Reset     bool              `json:"reset,omitempty"`
	TimeoutMs int               `json:"timeoutMs,omitempty"`
}

func (c *codeInput) validate() error {
	if len(c.Args) > maxArgs {
		return live.Errorf(live.CodeInvalid, "args holds at most %d values", maxArgs)
	}
	if c.Session != "" && !sessionPattern.MatchString(c.Session) {
		return live.Errorf(live.CodeInvalid, "session must be 1 to 32 letters, digits, _ - or .")
	}
	if c.TimeoutMs == 0 {
		c.TimeoutMs = defaultTimeoutMs
	}
	if c.TimeoutMs < 100 || c.TimeoutMs > maxTimeoutMs {
		return live.Errorf(live.CodeInvalid, "timeoutMs must be between 100 and %d", maxTimeoutMs)
	}
	return nil
}

func (c *codeInput) request(t target, code string) request {
	return request{Resource: t.resource, Code: code, Args: c.Args, Session: c.Session, Reset: c.Reset, TimeoutMs: c.TimeoutMs}
}

// Outcome is what the engine reports for one run. A script that raises an
// error is an outcome with ok false: the run itself worked.
type Outcome struct {
	OK              bool            `json:"ok"`
	Count           int             `json:"count,omitempty"`
	Values          json.RawMessage `json:"values,omitempty"`
	Truncated       bool            `json:"truncated,omitempty"`
	Entities        json.RawMessage `json:"entities,omitempty"`
	Output          string          `json:"output,omitempty"`
	OutputTruncated bool            `json:"outputTruncated,omitempty"`
	DurationMs      int64           `json:"durationMs"`
	Error           *ScriptError    `json:"error,omitempty"`
}

// ScriptError describes why the code did not finish: kind is compile, runtime,
// aborted (a loop that never waited), timeout (still waiting) or cancelled.
type ScriptError struct {
	Kind    string          `json:"kind"`
	Message string          `json:"message"`
	At      string          `json:"at,omitempty"`
	Line    int             `json:"line,omitempty"`
	Value   json.RawMessage `json:"value,omitempty"`
	Stack   string          `json:"stack,omitempty"`
}

// RunResult is the answer of eval.lua and eval.file.
type RunResult struct {
	Side     string `json:"side"`
	Client   string `json:"client,omitempty"`
	Resource string `json:"resource"`
	Session  string `json:"session,omitempty"`
	Outcome
}

type runner struct{ env *live.Env }

// call runs one eval.run on the target, sending the engine when the companion
// does not have it yet.
func (r *runner) call(ctx context.Context, t target, req request) (*Outcome, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutMs)*time.Millisecond+margin)
	defer cancel()
	req.Version = engineVersion
	for sent := false; ; sent = true {
		var out Outcome
		var err error
		if t.side == "server" {
			err = r.env.Companion.Server(ctx, "eval.run", &req, &out)
		} else {
			err = r.env.Companion.Client(ctx, t.client, "eval.run", &req, &out)
		}
		var failure *live.Error
		if !sent && errors.As(err, &failure) && failure.Code == live.CodeNotFound && strings.HasPrefix(failure.Message, errEngineNeeded) {
			req.Engine = engineSource
			continue
		}
		return &out, err
	}
}

// exec runs code for the user and records the run in the timeline.
func (r *runner) exec(ctx context.Context, action string, t target, c *codeInput, code, chunk string, file bool, label string) (*RunResult, error) {
	started := time.Now()
	req := c.request(t, code)
	req.Chunk, req.File = chunk, file
	out, err := r.call(ctx, t, req)
	r.record(action, t, label, c.Session, started, out, err)
	if err != nil {
		return nil, err
	}
	return &RunResult{Side: t.side, Client: t.client, Resource: t.resource, Session: c.Session, Outcome: *out}, nil
}

// record puts the run in the timeline: where, the first characters of the
// code and how it ended. Argument values are not kept: they may be secrets.
func (r *runner) record(action string, t target, text, session string, started time.Time, out *Outcome, err error) {
	data := map[string]any{"side": t.side, "resource": t.resource, "ok": err == nil && out != nil && out.OK, "durationMs": time.Since(started).Milliseconds()}
	if session != "" {
		data["session"] = session
	}
	switch {
	case err != nil:
		data["error"] = err.Error()
	case out != nil && out.Error != nil:
		data["error"] = out.Error.Kind + ": " + out.Error.Message
	}
	encoded, _ := json.Marshal(data)
	r.env.Timeline.Append(live.Entry{Source: live.SourceAgent, Kind: live.KindAction, Name: action, Client: t.client, Resource: t.resource, Text: firstRunes(text, recordedCode), Data: encoded})
}

func firstRunes(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	return string([]rune(text)[:n]) + "…"
}

// Register adds the eval.* actions.
func Register(env *live.Env) error {
	r := &runner{env: env}
	w := newWatches(r)
	env.Registry.Add(
		r.luaAction(),
		r.fileAction(),
		w.watchAction(),
		w.unwatchAction(),
		w.watchesAction(),
		r.helperAction("eval.probe", false, probeSchema, probeSource, "probe", probeArgs),
		r.helperAction("eval.unprobe", false, unprobeSchema, probeSource, "probe", unprobeArgs),
		r.helperAction("eval.probes", true, listSchema, probeSource, "probe", listArgs),
		r.helperAction("eval.inspect", true, inspectSchema, inspectSource, "inspect", inspectArgs),
		r.helperAction("eval.patch", false, patchSchema, patchSource, "patch", patchArgs),
		r.helperAction("eval.unpatch", false, unpatchSchema, patchSource, "patch", unpatchArgs),
		r.helperAction("eval.patches", true, listSchema, patchSource, "patch", listArgs),
	)
	env.Registry.OnStop(w.stopAll)
	return nil
}

type luaArgs struct {
	place
	codeInput
	Code string `json:"code"`
}

func (r *runner) luaAction() live.Action {
	return live.Action{
		Name: "eval.lua", Input: json.RawMessage(luaSchema), Timeout: -1,
		Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a luaArgs
			if err := live.Decode(raw, &a); err != nil {
				return nil, err
			}
			t, err := a.resolve(r.env, false)
			if err != nil {
				return nil, err
			}
			if a.Code == "" || len(a.Code) > maxCode {
				return nil, live.Errorf(live.CodeInvalid, "code must hold 1 to %d bytes", maxCode)
			}
			if err := a.validate(); err != nil {
				return nil, err
			}
			return r.exec(ctx, "eval.lua", t, &a.codeInput, a.Code, "", false, a.Code)
		},
	}
}
