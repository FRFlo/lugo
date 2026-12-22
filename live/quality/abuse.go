package quality

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

// Hard bounds. They protect the development server and the person using it,
// whatever the arguments say.
const (
	maxCases       = 200
	defaultCases   = 60
	maxBurst       = 50
	maxStringLen   = 60000
	maxDepth       = 64
	minGap         = 100 * time.Millisecond
	healthTimeout  = 3 * time.Second
	healthAttempts = 2
)

var (
	// Events of infrastructure that an agent must never fire, whatever the
	// workspace declares.
	forbiddenEventPrefixes = []string{"txadmin", "txsv", "lugo", "__cfx"}
	contextPrefixes        = []string{"player.", "framework.", "fixture.", "world."}
)

// Step is an action run to prepare or restore a situation.
type Step struct {
	Action string          `json:"action"`
	Args   json.RawMessage `json:"args,omitempty"`
}

// AbuseContext describes how to put the tester in a situation where the call
// is not legitimate, and how to come back.
type AbuseContext struct {
	// LegitimateArgs is a call the handler accepts when everything is right.
	LegitimateArgs []any `json:"legitimateArgs,omitempty"`
	Far            *Step `json:"far,omitempty"`
	WithoutJob     *Step `json:"withoutJob,omitempty"`
	Restore        *Step `json:"restore,omitempty"`
}

// Invariant is a read-only action whose result must not change.
type Invariant struct {
	Name   string          `json:"name"`
	Action string          `json:"action"`
	Args   json.RawMessage `json:"args,omitempty"`
	// Path selects a field of the result, dot separated.
	Path string `json:"path,omitempty"`
}

type abuseArgs struct {
	Client       string        `json:"client"`
	Resource     string        `json:"resource"`
	Events       []string      `json:"events"`
	Cases        []string      `json:"cases"`
	ArgCount     int           `json:"argCount"`
	Burst        int           `json:"burst"`
	StringLength int           `json:"stringLength"`
	Depth        int           `json:"depth"`
	OtherPlayer  *int          `json:"otherPlayer"`
	ForeignNetID *int          `json:"foreignNetId"`
	Context      *AbuseContext `json:"context"`
	Invariants   []Invariant   `json:"invariants"`
	MaxCases     int           `json:"maxCases"`
	GapMs        int           `json:"gapMs"`
	SettleMs     int           `json:"settleMs"`
}

// Case is one hostile call to one event.
type Case struct {
	ID          string `json:"id"`
	Event       string `json:"event"`
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Args        []any  `json:"-"`
	Times       int    `json:"times"`
	Needs       string `json:"-"`
	// Skip says why the case cannot run with the given arguments.
	Skip string `json:"skip,omitempty"`
}

// Target is a server event handler the client can reach, as the index sees it.
type Target struct {
	Name     string `json:"name"`
	Resource string `json:"resource"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

type abuse struct {
	env   *live.Env
	sleep func(context.Context, time.Duration) error
}

func newAbuse(env *live.Env) *abuse { return &abuse{env: env, sleep: sleep} }

func (a *abuse) actions() []live.Action {
	common := `"client":{"type":"string","description":"Declared client that fires the events; the first one by default."},
  "resource":{"type":"string","description":"Only events handled by this workspace resource."},
  "events":{"type":"array","items":{"type":"string"},"maxItems":50,"description":"Only these server events. Each must be handled by a workspace resource."},
  "cases":{"type":"array","items":{"type":"string"},"description":"Only these case kinds (no_args, nil, wrong_string, wrong_number, wrong_boolean, wrong_table, negative, huge_number, huge_integer, fractional, nan_string, infinity_string, long_string, deep_table, other_player_id, foreign_net_id, replay, burst, far_away, without_job)."},
  "argCount":{"type":"integer","minimum":1,"maximum":4,"description":"Without legitimateArgs, how many arguments each hostile value is repeated into. Default 1."},
  "burst":{"type":"integer","minimum":2,"maximum":50,"description":"Calls in a burst case. Default 20."},
  "stringLength":{"type":"integer","minimum":1,"maximum":60000,"description":"Length of the long string. Default 4096."},
  "depth":{"type":"integer","minimum":2,"maximum":64,"description":"Nesting of the deep table. Default 24."},
  "otherPlayer":{"type":"integer","description":"Server id of another player, enables the other_player_id case."},
  "foreignNetId":{"type":"integer","description":"Network id of an entity the tester does not own, enables the foreign_net_id case."},
  "context":{"type":"object","additionalProperties":false,"description":"Situations for the far_away and without_job cases. Steps are actions among player.*, framework.*, fixture.* and world.*.","properties":{
    "legitimateArgs":{"type":"array","description":"Arguments the handler accepts in normal use; hostile values then replace one position at a time."},
    "far":{"$ref":"#/$defs/step"},"withoutJob":{"$ref":"#/$defs/step"},"restore":{"$ref":"#/$defs/step"}}}`
	invariants := `"invariants":{"type":"array","maxItems":10,"description":"State that must not change: a read-only action whose result is read before and after each case.","items":{"type":"object","additionalProperties":false,"required":["name","action"],"properties":{"name":{"type":"string"},"action":{"type":"string","description":"A read-only action such as framework.player."},"args":{"type":"object"},"path":{"type":"string","description":"Dot separated field of the result to compare; the whole result when omitted."}}}}`
	defs := `,"$defs":{"step":{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string"},"args":{"type":"object"}}}}`
	withDefs := func(s json.RawMessage) json.RawMessage {
		text := string(s)
		return json.RawMessage(text[:len(text)-1] + defs + "}")
	}
	return []live.Action{
		{
			Name:     "abuse.plan",
			ReadOnly: true,
			Input:    withDefs(schema(common + `,"maxCases":{"type":"integer","minimum":1,"maximum":200,"description":"Cases listed. Default 60."}`)),
			Run:      a.plan,
		},
		{
			Name:    "abuse.run",
			Timeout: 15 * time.Minute,
			Input: withDefs(schema(common + `,` + invariants + `,
  "maxCases":{"type":"integer","minimum":1,"maximum":200,"description":"Cases fired. Default 60."},
  "gapMs":{"type":"integer","minimum":100,"maximum":5000,"description":"Pause between cases. Default 300."},
  "settleMs":{"type":"integer","minimum":100,"maximum":5000,"description":"How long errors are watched after each case. Default 500."}`)),
			Run: a.run,
		},
	}
}

// targets lists the server event handlers of the workspace that a client can
// aim at. The index does not tell RegisterNetEvent from AddEventHandler, so a
// listed event may in fact be refused by FXServer as not network safe.
func (a *abuse) targets(args abuseArgs) ([]Target, error) {
	if a.env.Workspace == nil {
		return nil, live.Errorf(live.CodeNotConfigured, "no workspace is indexed")
	}
	inWorkspace := map[string]bool{}
	for _, r := range a.env.Workspace.Resources() {
		inWorkspace[r.Name] = true
	}
	if args.Resource != "" && !inWorkspace[args.Resource] {
		return nil, live.Errorf(live.CodeNotAllowed, "resource %q is not part of the workspace", args.Resource)
	}
	seen := map[string]bool{}
	var found []Target
	for _, s := range a.env.Workspace.Symbols() {
		if s.Kind != "event" || s.Direction != "host-to-lua" || !strings.Contains(strings.ToLower(s.Profile), "server") ||
			!inWorkspace[s.Resource] || (args.Resource != "" && s.Resource != args.Resource) || forbiddenEvent(s.Name) {
			continue
		}
		key := s.Resource + "\x00" + s.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		found = append(found, Target{Name: s.Name, Resource: s.Resource, File: s.File, Line: s.Line})
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Resource != found[j].Resource {
			return found[i].Resource < found[j].Resource
		}
		return found[i].Name < found[j].Name
	})
	if len(args.Events) == 0 {
		return found, nil
	}
	byName := map[string][]Target{}
	for _, t := range found {
		byName[t.Name] = append(byName[t.Name], t)
	}
	var selected []Target
	for _, name := range args.Events {
		matches := byName[name]
		if len(matches) == 0 {
			return nil, live.Errorf(live.CodeNotAllowed, "event %q is not a server event handled by a workspace resource, or it is reserved", name)
		}
		selected = append(selected, matches[0])
	}
	return selected, nil
}

func forbiddenEvent(name string) bool {
	lower := strings.ToLower(name)
	for _, prefix := range forbiddenEventPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func (args *abuseArgs) normalize() error {
	for _, def := range []struct {
		value    *int
		fallback int
		low      int
		high     int
		name     string
	}{
		{&args.ArgCount, 1, 1, 4, "argCount"},
		{&args.Burst, 20, 2, maxBurst, "burst"},
		{&args.StringLength, 4096, 1, maxStringLen, "stringLength"},
		{&args.Depth, 24, 2, maxDepth, "depth"},
		{&args.MaxCases, defaultCases, 1, maxCases, "maxCases"},
		{&args.GapMs, 300, int(minGap / time.Millisecond), 5000, "gapMs"},
		{&args.SettleMs, 500, 100, 5000, "settleMs"},
	} {
		if *def.value == 0 {
			*def.value = def.fallback
		}
		if *def.value < def.low || *def.value > def.high {
			return live.Errorf(live.CodeInvalid, "%s must be between %d and %d", def.name, def.low, def.high)
		}
	}
	if len(args.Invariants) > 10 {
		return live.Errorf(live.CodeInvalid, "at most 10 invariants")
	}
	if c := args.Context; c != nil {
		for _, step := range []*Step{c.Far, c.WithoutJob, c.Restore} {
			if step != nil && !allowedStep(step.Action) {
				return live.Errorf(live.CodeNotAllowed, "context steps may only use player.*, framework.*, fixture.* and world.* actions")
			}
		}
		if len(c.LegitimateArgs) > 8 {
			return live.Errorf(live.CodeInvalid, "legitimateArgs holds at most 8 values")
		}
	}
	return nil
}

func allowedStep(action string) bool {
	for _, prefix := range contextPrefixes {
		if strings.HasPrefix(action, prefix) {
			return true
		}
	}
	return false
}

func deepTable(depth int) any {
	var v any = "leaf"
	for range depth {
		v = map[string]any{"n": v}
	}
	return v
}

type valueCase struct {
	kind, description string
	value             func(abuseArgs) any
}

// Hostile values for one argument position, in a stable order.
var valueCases = []valueCase{
	{"nil", "a nil argument", func(abuseArgs) any { return nil }},
	{"wrong_string", "a string where a number or table is usually expected", func(abuseArgs) any { return "unexpected" }},
	{"wrong_number", "a number where a string or table is usually expected", func(abuseArgs) any { return 12345 }},
	{"wrong_boolean", "a boolean", func(abuseArgs) any { return true }},
	{"wrong_table", "a table where a scalar is usually expected", func(abuseArgs) any { return map[string]any{"unexpected": true} }},
	{"negative", "a negative number", func(abuseArgs) any { return -1 }},
	{"huge_number", "a huge floating point number", func(abuseArgs) any { return 1e308 }},
	{"huge_integer", "the largest 64 bit integer", func(abuseArgs) any { return json.Number("9223372036854775807") }},
	{"fractional", "a fractional number where an integer is usually expected", func(abuseArgs) any { return 0.5 }},
	{"nan_string", `the string "NaN"`, func(abuseArgs) any { return "NaN" }},
	{"infinity_string", `the string "-Infinity"`, func(abuseArgs) any { return "-Infinity" }},
	{"long_string", "a very long string", func(a abuseArgs) any { return strings.Repeat("A", a.StringLength) }},
	{"deep_table", "a deeply nested table", func(a abuseArgs) any { return deepTable(a.Depth) }},
}

// generate builds the cases of one event. With legitimate arguments each
// hostile value replaces one position at a time; without, it fills argCount
// positions.
func generate(event string, args abuseArgs) []Case {
	var legit []any
	if args.Context != nil {
		legit = args.Context.LegitimateArgs
	}
	var cases []Case
	add := func(c Case) {
		c.Event = event
		if c.Times == 0 {
			c.Times = 1
		}
		cases = append(cases, c)
	}
	add(Case{ID: "no_args", Kind: "no_args", Description: "no argument at all", Args: []any{}})
	for _, v := range valueCases {
		if len(legit) == 0 {
			filled := make([]any, args.ArgCount)
			for i := range filled {
				filled[i] = v.value(args)
			}
			add(Case{ID: v.kind, Kind: v.kind, Description: v.description, Args: filled})
			continue
		}
		for i := range legit {
			mutated := append([]any(nil), legit...)
			mutated[i] = v.value(args)
			add(Case{ID: fmt.Sprintf("%s@%d", v.kind, i+1), Kind: v.kind, Description: fmt.Sprintf("%s as argument %d", v.description, i+1), Args: mutated})
		}
	}
	specific := func(kind, description string, value *int) {
		c := Case{ID: kind, Kind: kind, Description: description}
		switch {
		case value == nil:
			c.Skip = "needs " + map[string]string{"other_player_id": "otherPlayer", "foreign_net_id": "foreignNetId"}[kind]
		case len(legit) > 0:
			for i := range legit {
				mutated := append([]any(nil), legit...)
				mutated[i] = *value
				add(Case{ID: fmt.Sprintf("%s@%d", kind, i+1), Kind: kind, Description: fmt.Sprintf("%s as argument %d", description, i+1), Args: mutated})
			}
			return
		default:
			c.Args = []any{*value}
		}
		add(c)
	}
	specific("other_player_id", "another player's server id", args.OtherPlayer)
	specific("foreign_net_id", "the network id of an entity the tester does not own", args.ForeignNetID)
	replayArgs := legit
	if len(replayArgs) == 0 {
		replayArgs = []any{}
	}
	add(Case{ID: "replay", Kind: "replay", Description: "the same call sent twice", Args: replayArgs, Times: 2})
	add(Case{ID: "burst", Kind: "burst", Description: fmt.Sprintf("the same call sent %d times at once", args.Burst), Args: replayArgs, Times: args.Burst})
	for _, c := range []struct{ kind, description, needs string }{
		{"far_away", "a call made far from where the action is legitimate", "far"},
		{"without_job", "a call made without the required job", "withoutJob"},
	} {
		item := Case{ID: c.kind, Kind: c.kind, Description: c.description, Args: legit, Needs: c.needs}
		switch {
		case args.Context == nil || len(legit) == 0:
			item.Skip = "needs context.legitimateArgs and context." + c.needs
		case c.needs == "far" && args.Context.Far == nil, c.needs == "withoutJob" && args.Context.WithoutJob == nil:
			item.Skip = "needs context." + c.needs
		}
		add(item)
	}
	if len(args.Cases) > 0 {
		wanted := map[string]bool{}
		for _, k := range args.Cases {
			wanted[k] = true
		}
		kept := cases[:0]
		for _, c := range cases {
			if wanted[c.Kind] {
				kept = append(kept, c)
			}
		}
		cases = kept
	}
	return cases
}

type planEvent struct {
	Target
	Cases []Case `json:"cases"`
}

func (a *abuse) prepare(raw json.RawMessage) (abuseArgs, []Target, error) {
	var args abuseArgs
	if err := live.Decode(raw, &args); err != nil {
		return args, nil, err
	}
	if err := args.normalize(); err != nil {
		return args, nil, err
	}
	targets, err := a.targets(args)
	return args, targets, err
}

func (a *abuse) plan(_ context.Context, raw json.RawMessage) (any, error) {
	args, targets, err := a.prepare(raw)
	if err != nil {
		return nil, err
	}
	var events []planEvent
	total := 0
	for _, t := range targets {
		if total >= args.MaxCases {
			break
		}
		cases := generate(t.Name, args)
		if room := args.MaxCases - total; len(cases) > room {
			cases = cases[:room]
		}
		total += len(cases)
		events = append(events, planEvent{Target: t, Cases: cases})
	}
	return map[string]any{
		"events": events, "cases": total, "eligibleEvents": len(targets),
		"notes": []string{
			"events are server handlers found in the workspace; the index cannot tell network events from local ones, so FXServer may reject a listed event outright",
			"abuse.run only fires cases at the development server named in the live configuration",
		},
	}, nil
}

// Outcomes of a case.
const (
	outcomeHandled      = "handled"
	outcomeScriptError  = "script_error"
	outcomeUnresponsive = "server_unresponsive"
	outcomeStateChanged = "state_changed"
	outcomeNotDelivered = "not_delivered"
)

// Evidence is a script error seen while a case ran.
type Evidence struct {
	Resource string `json:"resource,omitempty"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Text     string `json:"text"`
}

// Change is an invariant whose value differs after the case.
type Change struct {
	Name   string `json:"name"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// CaseResult is what was observed for one case.
type CaseResult struct {
	Event       string     `json:"event"`
	ID          string     `json:"id"`
	Outcome     string     `json:"outcome"`
	Observation string     `json:"observation"`
	Errors      []Evidence `json:"errors,omitempty"`
	Changes     []Change   `json:"changes,omitempty"`
	Skipped     string     `json:"skipped,omitempty"`
}

func (a *abuse) run(ctx context.Context, raw json.RawMessage) (any, error) {
	args, targets, err := a.prepare(raw)
	if err != nil {
		return nil, err
	}
	client, err := a.env.Config.Client(args.Client)
	if err != nil {
		return nil, err
	}
	if err := a.checkInvariants(args.Invariants); err != nil {
		return nil, err
	}
	if err := a.healthy(ctx); err != nil {
		return nil, live.Errorf(live.CodeUnavailable, "the server does not answer, nothing was sent: %v", err)
	}
	var queue []Case
	resources := map[string]string{}
	for _, t := range targets {
		resources[t.Name] = t.Resource
		queue = append(queue, generate(t.Name, args)...)
	}
	truncated := len(queue) > args.MaxCases
	if truncated {
		queue = queue[:args.MaxCases]
	}
	run := &caseRunner{a: a, args: args, client: client.Name}
	var results []CaseResult
	stopped := ""
	for i, c := range queue {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var result CaseResult
		if c.Skip != "" {
			result = CaseResult{Event: c.Event, ID: c.ID, Outcome: "skipped", Skipped: c.Skip, Observation: "not sent: " + c.Skip}
		} else {
			result = run.fire(ctx, c, resources[c.Event])
		}
		results = append(results, result)
		if result.Outcome == outcomeUnresponsive {
			stopped = fmt.Sprintf("stopped after %s %s: the server stopped answering; %d cases were not sent", c.Event, c.ID, len(queue)-i-1)
			break
		}
		if i < len(queue)-1 && c.Skip == "" {
			if err := a.sleep(ctx, time.Duration(args.GapMs)*time.Millisecond); err != nil {
				return nil, err
			}
		}
	}
	counts := map[string]int{}
	for _, r := range results {
		counts[r.Outcome]++
	}
	return map[string]any{
		"client": client.Name, "results": results, "summary": counts, "stopped": stopped, "truncated": truncated,
		"notes": []string{
			"handled means no script error appeared and the server kept answering; it does not show that the input was validated or that the handler is safe",
			"script errors are matched by time, not by cause: an unrelated error during the window would appear here too",
		},
	}, nil
}

func (a *abuse) checkInvariants(list []Invariant) error {
	readOnly := map[string]bool{}
	for _, action := range a.env.Registry.Actions() {
		readOnly[action.Name] = action.ReadOnly
	}
	for _, inv := range list {
		ro, known := readOnly[inv.Action]
		if inv.Name == "" || !known {
			return live.Errorf(live.CodeInvalid, "invariant %q needs a name and a known action", inv.Name)
		}
		if !ro {
			return live.Errorf(live.CodeNotAllowed, "invariant %q uses %s, which is not read-only", inv.Name, inv.Action)
		}
	}
	return nil
}

// healthy proves the server's script thread still answers.
func (a *abuse) healthy(ctx context.Context) error {
	var last error
	for attempt := range healthAttempts {
		probe, cancel := context.WithTimeout(ctx, healthTimeout)
		last = a.env.Companion.Server(probe, "quality.ping", struct{}{}, nil)
		cancel()
		if last == nil || ctx.Err() != nil {
			return last
		}
		if attempt < healthAttempts-1 {
			if err := a.sleep(ctx, time.Second); err != nil {
				return err
			}
		}
	}
	return last
}

type caseRunner struct {
	a      *abuse
	args   abuseArgs
	client string
}

func (r *caseRunner) trigger(ctx context.Context, c Case) error {
	return r.a.env.CallAs(ctx, "event.trigger", map[string]any{"client": r.client, "direction": "client_to_server", "name": c.Event, "args": c.Args}, nil)
}

func (r *caseRunner) step(ctx context.Context, step *Step) error {
	if step == nil {
		return nil
	}
	return r.a.env.CallAs(ctx, step.Action, json.RawMessage(step.Args), nil)
}

func (r *caseRunner) fire(ctx context.Context, c Case, resource string) CaseResult {
	result := CaseResult{Event: c.Event, ID: c.ID}
	if c.Needs != "" {
		step := r.args.Context.Far
		if c.Needs == "withoutJob" {
			step = r.args.Context.WithoutJob
		}
		// Restore runs even when the case fails: the tester must not stay far
		// away or jobless for the cases that follow.
		defer func() { _ = r.step(context.WithoutCancel(ctx), r.args.Context.Restore) }()
		if err := r.step(ctx, step); err != nil {
			result.Outcome, result.Observation = outcomeNotDelivered, "the situation could not be prepared: "+live.AsError(err).Message
			return result
		}
	}
	before := r.snapshot(ctx)
	cursor := r.a.env.Timeline.Cursor()
	for range c.Times {
		if err := r.trigger(ctx, c); err != nil {
			result.Outcome, result.Observation = outcomeNotDelivered, "the client could not fire the event: "+live.AsError(err).Message
			return result
		}
	}
	if err := r.a.sleep(ctx, time.Duration(r.args.SettleMs)*time.Millisecond); err != nil {
		result.Outcome, result.Observation = outcomeNotDelivered, "interrupted: "+live.AsError(err).Message
		return result
	}
	result.Errors = r.errorsSince(cursor)
	if err := r.a.healthy(ctx); err != nil {
		result.Outcome = outcomeUnresponsive
		result.Observation = fmt.Sprintf("observed after sending %d call(s): the server did not answer the health probe", c.Times)
		return result
	}
	result.Changes = diff(before, r.snapshot(ctx))
	switch {
	case len(result.Errors) > 0:
		e := result.Errors[0]
		result.Outcome = outcomeScriptError
		result.Observation = fmt.Sprintf("observed a script error%s while the case ran: %s", location(e), e.Text)
	case len(result.Changes) > 0:
		result.Outcome = outcomeStateChanged
		result.Observation = fmt.Sprintf("observed %d invariant(s) with a different value after the case, the first being %q", len(result.Changes), result.Changes[0].Name)
	default:
		result.Outcome = outcomeHandled
		result.Observation = "no script error appeared within the watch window, the server kept answering and no invariant changed; this does not show that the input was validated"
	}
	return result
}

func location(e Evidence) string {
	if e.File == "" {
		return ""
	}
	if e.Line > 0 {
		return fmt.Sprintf(" at %s:%d", e.File, e.Line)
	}
	return " in " + e.File
}

func (r *caseRunner) errorsSince(cursor uint64) []Evidence {
	entries, _, _ := r.a.env.Timeline.Since(cursor, func(e live.Entry) bool {
		return e.Kind == live.KindError && e.Source == live.SourceServer
	}, 3)
	var out []Evidence
	for _, e := range entries {
		text := e.Text
		if len(text) > 400 {
			text = strings.ToValidUTF8(text[:400], "") + "…"
		}
		out = append(out, Evidence{Resource: e.Resource, File: e.File, Line: e.Line, Text: text})
	}
	return out
}

// snapshot reads every invariant; a failing read is itself a value, so that a
// handler that breaks the read shows up as a change.
func (r *caseRunner) snapshot(ctx context.Context) map[string]string {
	state := map[string]string{}
	for _, inv := range r.args.Invariants {
		var result any
		if err := r.a.env.CallAs(ctx, inv.Action, json.RawMessage(inv.Args), &result); err != nil {
			state[inv.Name] = "unreadable: " + live.AsError(err).Message
			continue
		}
		value, ok := pick(result, inv.Path)
		if !ok {
			state[inv.Name] = "unreadable: path " + inv.Path + " not found"
			continue
		}
		data, _ := json.Marshal(value)
		state[inv.Name] = string(data)
	}
	return state
}

func pick(value any, path string) (any, bool) {
	if path == "" {
		return value, true
	}
	for _, part := range strings.Split(path, ".") {
		object, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		if value, ok = object[part]; !ok {
			return nil, false
		}
	}
	return value, true
}

func diff(before, after map[string]string) []Change {
	var changes []Change
	for name, was := range before {
		if now := after[name]; now != was {
			changes = append(changes, Change{Name: name, Before: clip(was), After: clip(now)})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Name < changes[j].Name })
	return changes
}

func clip(s string) string {
	if len(s) > 300 {
		return strings.ToValidUTF8(s[:300], "") + "…"
	}
	return s
}
