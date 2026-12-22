// Package scenario lets an agent wait for and assert what the game does, and
// replay that proof: wait.*, scenario.* and change.*.
package scenario

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

//go:embed schema.json
var schemaJSON []byte

// feature holds what the actions share.
type feature struct {
	env             *live.Env
	locale          string
	teardownTimeout time.Duration
	// busy serialises runs: two scenarios would fight over one game.
	busy sync.Mutex
}

// Register adds the actions of the package.
func Register(env *live.Env) error {
	f := &feature{env: env, locale: os.Getenv("LUGO_MCP_LOCALE"), teardownTimeout: time.Minute}
	f.add()
	return nil
}

func (f *feature) actions() map[string]live.Action {
	list := f.env.Registry.Actions()
	byName := make(map[string]live.Action, len(list))
	for _, action := range list {
		byName[action.Name] = action
	}
	return byName
}

// input builds an action schema that shares the scenario definitions.
func input(properties map[string]any, required ...string) json.RawMessage {
	var schema struct {
		Defs map[string]any `json:"$defs"`
	}
	if err := json.Unmarshal(schemaJSON, &schema); err != nil {
		panic(err)
	}
	root := map[string]any{"type": "object", "additionalProperties": false, "properties": properties}
	if len(required) > 0 {
		root["required"] = required
	}
	// Only schemas that point into the shared definitions carry them.
	if probe, _ := json.Marshal(root); bytes.Contains(probe, []byte("#/$defs/")) {
		root["$defs"] = schema.Defs
	}
	data, _ := json.Marshal(root)
	return data
}

func matchProperties(extra map[string]any) map[string]any {
	props := map[string]any{
		"source":    map[string]any{"type": "string", "description": "server, client, nui or agent."},
		"kind":      map[string]any{"type": "string", "description": "log, error, event, state, sql, action, network or interrupt."},
		"client":    map[string]any{"type": "string"},
		"resource":  map[string]any{"type": "string"},
		"name":      map[string]any{"type": "string", "description": "Entry name, for example the event name."},
		"contains":  map[string]any{"type": "string", "description": "Substring of the entry text."},
		"pattern":   map[string]any{"type": "string", "description": "RE2 regular expression applied to the entry text."},
		"dataMatch": map[string]any{"description": "Partial JSON match on the entry data: every key given must match; an array matches when each of its elements is found."},
	}
	for key, value := range extra {
		props[key] = value
	}
	return props
}

func integer(description string) map[string]any {
	return map[string]any{"type": "integer", "minimum": 0, "description": description}
}

var scenarioRef = map[string]any{"$ref": "#/$defs/scenario"}

func (f *feature) add() {
	name := map[string]any{"type": "string", "description": "Scenario name: letters, digits, dash and underscore."}
	f.env.Registry.Add(
		live.Action{Name: "wait.entry", ReadOnly: true, Timeout: -1, Run: f.waitEntry, Input: input(matchProperties(map[string]any{
			"cursor":     integer("Only entries after this sequence number count. Default: now. Take it from a previous result before acting."),
			"timeoutSec": integer("Maximum wait, at most 300. Default 30, or 3 with absent."),
			"absent":     map[string]any{"type": "boolean", "description": "Succeed only if no matching entry appears during timeoutSec."},
		}))},
		live.Action{Name: "wait.until", ReadOnly: true, Timeout: -1, Run: f.waitUntil, Input: input(map[string]any{
			"action":     map[string]any{"type": "string", "description": "A read-only action to poll, for example live.status."},
			"with":       map[string]any{"type": "object", "description": "Arguments of the polled action."},
			"conditions": map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"$ref": "#/$defs/condition"}},
			"timeoutSec": integer("Maximum wait, at most 300. Default 30."),
			"intervalMs": integer("Pause between polls. Default 500."),
		}, "action", "conditions")},
		live.Action{Name: "scenario.run", Timeout: -1, Run: f.scenarioRun, Input: input(map[string]any{
			"name":      name,
			"scenario":  scenarioRef,
			"variables": map[string]any{"type": "object", "description": "Values overriding the scenario variables."},
			"repeat":    map[string]any{"type": "integer", "minimum": 1, "maximum": maxRepeat, "description": "Run N times to detect flakiness; the report gives the pass rate."},
		})},
		live.Action{Name: "scenario.save", Run: f.scenarioSave, Input: input(map[string]any{
			"name":     name,
			"scenario": scenarioRef,
			"replace":  map[string]any{"type": "boolean", "description": "Overwrite an existing scenario. Default: refuse."},
		}, "scenario")},
		live.Action{Name: "scenario.list", ReadOnly: true, Run: f.scenarioList, Input: input(map[string]any{})},
		live.Action{Name: "scenario.read", ReadOnly: true, Run: f.scenarioRead, Input: input(map[string]any{"name": name}, "name")},
		live.Action{Name: "scenario.delete", Run: f.scenarioDelete, Input: input(map[string]any{"name": name}, "name")},
		live.Action{Name: "scenario.report", ReadOnly: true, Run: f.scenarioReport, Input: input(map[string]any{
			"id": map[string]any{"type": "string", "description": "Report identifier returned by scenario.run or listed by scenario.reports."},
		}, "id")},
		live.Action{Name: "scenario.reports", ReadOnly: true, Run: f.scenarioReports, Input: input(map[string]any{
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": keptReports, "description": "Default 10."},
		})},
		live.Action{Name: "change.plan", ReadOnly: true, Run: f.changePlan, Input: input(map[string]any{"paths": pathsSchema})},
		live.Action{Name: "change.verify", Restart: true, Timeout: -1, Run: f.changeVerify, Input: input(map[string]any{
			"paths":       pathsSchema,
			"syncWaitSec": integer("Pause before acting, for files that reach the server by a sync. At most 120."),
			"settleSec":   integer("How long to watch for script errors after the restarts. Default 3, at most 60."),
			"scenarios":   map[string]any{"type": "boolean", "description": "Run the relevant saved scenarios. Default true."},
		})},
	)
}

var pathsSchema = map[string]any{"type": "array", "maxItems": 500, "items": map[string]any{"type": "string"},
	"description": "Workspace-relative paths that changed. Default: detect with git status."}

// Summary is the compact answer of scenario.run.
type Summary struct {
	Verdict    string        `json:"verdict"`
	Scenario   string        `json:"scenario"`
	DurationMs int64         `json:"durationMs"`
	Runs       int           `json:"runs"`
	PassRate   float64       `json:"passRate"`
	Steps      stepCounts    `json:"steps"`
	Failure    *Failure      `json:"failure,omitempty"`
	Errors     []ScriptError `json:"scriptErrors,omitempty"`
	ReportID   string        `json:"reportId,omitempty"`
	Report     string        `json:"report,omitempty"`
	HTML       string        `json:"html,omitempty"`
	ReportErr  string        `json:"reportError,omitempty"`
}

type stepCounts struct {
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
}

type runArgs struct {
	Name      string         `json:"name,omitempty"`
	Scenario  *Scenario      `json:"scenario,omitempty"`
	Variables map[string]any `json:"variables,omitempty"`
	Repeat    int            `json:"repeat,omitempty"`
}

func (f *feature) scenarioRun(ctx context.Context, raw json.RawMessage) (any, error) {
	var args runArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	if (args.Name == "") == (args.Scenario == nil) {
		return nil, live.Errorf(live.CodeInvalid, "give either name or scenario")
	}
	sc := args.Scenario
	if sc == nil {
		var err error
		if sc, _, err = f.read(args.Name); err != nil {
			return nil, err
		}
	}
	if args.Repeat < 0 || args.Repeat > maxRepeat {
		return nil, live.Errorf(live.CodeInvalid, "repeat must be between 1 and %d", maxRepeat)
	}
	if err := sc.validate(f.actions()); err != nil {
		return nil, err
	}
	if !f.busy.TryLock() {
		return nil, live.Errorf(live.CodeUnavailable, "another scenario is running").WithHint("Wait for it to finish, then run again.")
	}
	defer f.busy.Unlock()
	return f.runScenario(ctx, sc, args.Variables, max(args.Repeat, 1)), nil
}

// runScenario runs the scenario repeat times and writes its report. The caller holds f.busy.
func (f *feature) runScenario(ctx context.Context, sc *Scenario, overrides map[string]any, repeat int) *Summary {
	if sc.Name == "" {
		sc.Name = "inline"
	}
	started := time.Now()
	report := &Report{ID: newReportID(sc.Name, started), Scenario: sc.Name, Description: sc.Description, Resources: sc.Resources,
		Started: started, Repeat: repeat, UsageBefore: f.env.Registry.Usage()}
	passed, cancelled := 0, false
	for i := 1; i <= repeat && !cancelled; i++ {
		run := f.execute(ctx, sc, overrides, i)
		report.Runs = append(report.Runs, run)
		switch run.Verdict {
		case Passed:
			passed++
		case Cancelled:
			cancelled = true
		}
	}
	report.DurationMs = time.Since(started).Milliseconds()
	report.PassRate = float64(passed) / float64(len(report.Runs))
	switch {
	case cancelled:
		report.Verdict = Cancelled
	case passed == len(report.Runs):
		report.Verdict = Passed
	case passed > 0:
		report.Verdict = Flaky
	default:
		report.Verdict = Failed
	}
	report.DiffStat = f.diffStat()
	report.UsageAfter = f.env.Registry.Usage()
	summary := &Summary{Verdict: report.Verdict, Scenario: sc.Name, DurationMs: report.DurationMs, Runs: len(report.Runs), PassRate: report.PassRate, ReportID: report.ID}
	shown := report.Runs[0]
	for _, run := range report.Runs {
		if run.Failure != nil {
			shown = run
			break
		}
	}
	summary.Failure, summary.Errors = shown.Failure, shown.Errors[:min(len(shown.Errors), 10)]
	for _, step := range shown.Steps {
		switch step.Status {
		case Passed:
			summary.Steps.Passed++
		case Failed:
			summary.Steps.Failed++
		default:
			summary.Steps.Skipped++
		}
	}
	var err error
	if summary.Report, summary.HTML, err = f.writeReport(report); err != nil {
		summary.ReportErr = err.Error()
	}
	return summary
}

func (f *feature) scenarioSave(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name     string    `json:"name"`
		Scenario *Scenario `json:"scenario"`
		Replace  bool      `json:"replace"`
	}
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	if args.Scenario == nil {
		return nil, live.Errorf(live.CodeInvalid, "scenario is required")
	}
	name := args.Name
	if name == "" {
		name = args.Scenario.Name
	}
	path, err := f.write(name, args.Scenario, args.Replace)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": name, "path": path}, nil
}

func (f *feature) scenarioList(context.Context, json.RawMessage) (any, error) {
	infos, _, err := f.list()
	if err != nil {
		return nil, err
	}
	return map[string]any{"scenarios": infos}, nil
}

type nameArgs struct {
	Name string `json:"name"`
}

func (f *feature) scenarioRead(_ context.Context, raw json.RawMessage) (any, error) {
	var args nameArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	sc, _, err := f.read(args.Name)
	return sc, err
}

func (f *feature) scenarioDelete(_ context.Context, raw json.RawMessage) (any, error) {
	var args nameArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	if err := f.remove(args.Name); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": args.Name}, nil
}

func (f *feature) scenarioReport(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID string `json:"id"`
	}
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	data, html, err := f.readReport(args.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"report": json.RawMessage(data), "html": html}, nil
}

func (f *feature) scenarioReports(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	if args.Limit <= 0 {
		args.Limit = 10
	}
	infos, err := f.reports(min(args.Limit, keptReports))
	if err != nil {
		return nil, err
	}
	return map[string]any{"reports": infos}, nil
}
