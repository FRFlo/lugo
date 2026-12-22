package eval

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

// The helpers are Lua chunks that run in the target resource through eval.run,
// next to the code they act on.
var (
	//go:embed probe.lua
	probeSource string
	//go:embed patch.lua
	patchSource string
	//go:embed inspect.lua
	inspectSource string
)

const helperTimeoutMs = 10_000

type helperArgs = map[string]any

// helperAction exposes one helper. parse validates the arguments and returns
// where to run, what to hand the chunk and a label for the timeline.
func (r *runner) helperAction(name string, readOnly bool, schema, snippet, chunk string, parse func(json.RawMessage) (place, helperArgs, string, error)) live.Action {
	return live.Action{
		Name: name, Input: json.RawMessage(schema), ReadOnly: readOnly, Timeout: -1,
		Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
			p, args, label, err := parse(raw)
			if err != nil {
				return nil, err
			}
			t, err := p.resolve(r.env, name != "eval.inspect")
			if err != nil {
				return nil, err
			}
			started := time.Now()
			result, err := r.helper(ctx, t, snippet, chunk, args)
			if !readOnly {
				out := &Outcome{OK: err == nil}
				r.record(name, t, label, "", started, out, err)
			}
			if err != nil {
				return nil, err
			}
			result["side"], result["resource"] = t.side, t.resource
			if t.client != "" {
				result["client"] = t.client
			}
			return result, nil
		},
	}
}

// helper runs one helper chunk and returns the table it answers.
func (r *runner) helper(ctx context.Context, t target, snippet, chunk string, args helperArgs) (map[string]any, error) {
	encoded, err := json.Marshal(args)
	if err != nil {
		return nil, live.Errorf(live.CodeInvalid, "arguments cannot be encoded: %v", err)
	}
	out, err := r.call(ctx, t, request{Resource: t.resource, Code: snippet, Args: []json.RawMessage{encoded}, TimeoutMs: helperTimeoutMs, Chunk: "=eval." + chunk, File: true})
	if err != nil {
		return nil, err
	}
	if !out.OK {
		return nil, live.Errorf(live.CodeFailed, "%s in %s: %s", out.Error.Kind, t.resource, out.Error.Message)
	}
	var values []json.RawMessage
	var result map[string]any
	if json.Unmarshal(out.Values, &values) != nil || len(values) == 0 || json.Unmarshal(values[0], &result) != nil {
		return nil, live.Errorf(live.CodeFailed, "the %s helper answered nothing usable", chunk)
	}
	if failure, ok := result["fail"].(map[string]any); ok {
		code, _ := failure["code"].(string)
		message, _ := failure["message"].(string)
		return nil, live.Errorf(code, "%s", message)
	}
	return result, nil
}

type pathArgs struct {
	place
	Path string `json:"path"`
}

func (a *pathArgs) check() error {
	if a.Path == "" || len(a.Path) > 200 {
		return live.Errorf(live.CodeInvalid, "path must hold 1 to 200 characters")
	}
	return nil
}

type probeInput struct {
	pathArgs
	Condition string `json:"condition,omitempty"`
	MaxHits   int    `json:"maxHits,omitempty"`
}

func probeArgs(raw json.RawMessage) (place, helperArgs, string, error) {
	var a probeInput
	if err := live.Decode(raw, &a); err != nil {
		return place{}, nil, "", err
	}
	if err := a.check(); err != nil {
		return place{}, nil, "", err
	}
	if len(a.Condition) > 500 || a.MaxHits < 0 || a.MaxHits > 1000 {
		return place{}, nil, "", live.Errorf(live.CodeInvalid, "condition holds at most 500 characters and maxHits is 1 to 1000")
	}
	args := helperArgs{"action": "add", "path": a.Path}
	if a.Condition != "" {
		args["condition"] = a.Condition
	}
	if a.MaxHits > 0 {
		args["maxHits"] = a.MaxHits
	}
	return a.place, args, "probe " + a.Path + conditionLabel(a.Condition), nil
}

func conditionLabel(condition string) string {
	if condition == "" {
		return ""
	}
	return " when " + condition
}

func unprobeArgs(raw json.RawMessage) (place, helperArgs, string, error) {
	return removeArgs(raw, "unprobe ")
}

func unpatchArgs(raw json.RawMessage) (place, helperArgs, string, error) {
	return removeArgs(raw, "unpatch ")
}

func removeArgs(raw json.RawMessage, label string) (place, helperArgs, string, error) {
	var a pathArgs
	if err := live.Decode(raw, &a); err != nil {
		return place{}, nil, "", err
	}
	if err := a.check(); err != nil {
		return place{}, nil, "", err
	}
	return a.place, helperArgs{"action": "remove", "path": a.Path}, label + a.Path, nil
}

func listArgs(raw json.RawMessage) (place, helperArgs, string, error) {
	var a struct{ place }
	if err := live.Decode(raw, &a); err != nil {
		return place{}, nil, "", err
	}
	return a.place, helperArgs{"action": "list"}, "", nil
}

func patchArgs(raw json.RawMessage) (place, helperArgs, string, error) {
	var a struct {
		pathArgs
		Source string `json:"source"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return place{}, nil, "", err
	}
	if err := a.check(); err != nil {
		return place{}, nil, "", err
	}
	if a.Source == "" || len(a.Source) > 50_000 {
		return place{}, nil, "", live.Errorf(live.CodeInvalid, "source must hold 1 to 50000 bytes")
	}
	return a.place, helperArgs{"action": "add", "path": a.Path, "source": a.Source}, "patch " + a.Path + ": " + strings.TrimSpace(a.Source), nil
}

func inspectArgs(raw json.RawMessage) (place, helperArgs, string, error) {
	var a struct {
		pathArgs
		Globals bool `json:"globals,omitempty"`
		MaxKeys int  `json:"maxKeys,omitempty"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return place{}, nil, "", err
	}
	if a.Globals == (a.Path != "") {
		return place{}, nil, "", live.Errorf(live.CodeInvalid, "give either path or globals")
	}
	if a.Path != "" {
		if err := a.check(); err != nil {
			return place{}, nil, "", err
		}
	}
	if a.MaxKeys < 0 || a.MaxKeys > 500 {
		return place{}, nil, "", live.Errorf(live.CodeInvalid, "maxKeys must be between 1 and 500")
	}
	args := helperArgs{"path": a.Path, "globals": a.Globals}
	if a.MaxKeys > 0 {
		args["maxKeys"] = a.MaxKeys
	}
	return a.place, args, "", nil
}
