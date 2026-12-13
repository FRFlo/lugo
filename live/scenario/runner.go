package scenario

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	maxCaptures = 12
	maxRepeat   = 20
	capturePNG  = "game.capture"
)

// Verdicts and statuses.
const (
	Passed    = "passed"
	Failed    = "failed"
	Flaky     = "flaky"
	Cancelled = "cancelled"
	Skipped   = "skipped"
)

type pngImage interface{ ImagePNG() ([]byte, error) }

// runner executes one run of a scenario.
type runner struct {
	f        *feature
	sc       *Scenario
	vars     map[string]any
	run      *Run
	actions  map[string]live.Action
	cursor   uint64
	canShoot bool
}

// execute runs setup, steps and teardown once and always returns a run.
func (f *feature) execute(parent context.Context, sc *Scenario, overrides map[string]any, index int) *Run {
	r := &runner{f: f, sc: sc, vars: map[string]any{}, run: &Run{Index: index}, actions: f.actions()}
	for name, value := range sc.Variables {
		r.vars[name] = value
	}
	for name, value := range overrides {
		r.vars[name] = value
	}
	_, r.canShoot = r.actions[capturePNG]
	started := time.Now()
	timeout := time.Duration(sc.TimeoutSec) * time.Second
	if sc.TimeoutSec == 0 {
		timeout = defaultTimeout * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	r.cursor = f.env.Timeline.Cursor()
	if !r.phase(ctx, "setup", sc.Setup) {
		r.capture(ctx, "before", true)
		r.phase(ctx, "steps", sc.Steps)
		r.capture(ctx, "after", true)
	}
	r.checkErrors()
	cancel()
	r.teardown(parent)
	r.run.DurationMs = time.Since(started).Milliseconds()
	switch {
	case parent.Err() != nil || f.env.Registry.Usage().Stopped != "":
		r.run.Verdict = Cancelled
	case r.run.Failure != nil:
		r.run.Verdict = Failed
	default:
		r.run.Verdict = Passed
	}
	return r.run
}

// teardown restores the world. It survives the cancellation of the run but not
// an emergency stop, after which nothing may act.
func (r *runner) teardown(parent context.Context) {
	if len(r.sc.Teardown) == 0 {
		return
	}
	if stopped := r.f.env.Registry.Usage().Stopped; stopped != "" {
		r.run.Steps = append(r.run.Steps, StepReport{Phase: "teardown", Name: "teardown", Status: Skipped, Message: "live control was stopped: " + stopped})
		return
	}
	base := r.f.env.Context
	if base == nil {
		base = context.WithoutCancel(parent)
	}
	ctx, cancel := context.WithTimeout(base, r.f.teardownTimeout)
	defer cancel()
	r.phase(ctx, "teardown", r.sc.Teardown)
}

// checkErrors records script errors of the scenario's resources.
func (r *runner) checkErrors() {
	if len(r.sc.Resources) == 0 {
		return
	}
	r.run.Errors = r.f.scriptErrors(r.cursor, r.sc.Resources)
	if len(r.run.Errors) > 0 && !r.sc.AllowErrors {
		first := r.run.Errors[0]
		r.fail(Failure{Phase: "run", Message: fmt.Sprintf("script error in %s during the run: %s%s", first.Resource, first.Text, first.location()),
			Expected: "no script error in " + fmt.Sprint(r.sc.Resources), Actual: fmt.Sprintf("%d script error(s)", len(r.run.Errors))})
	}
}

func (r *runner) fail(failure Failure) {
	if r.run.Failure == nil {
		r.run.Failure = &failure
	}
}

// phase runs steps in order and reports whether one of them failed.
func (r *runner) phase(ctx context.Context, name string, steps []Step) (failed bool) {
	aborted := false
	for i, step := range steps {
		label := step.Name
		if label == "" {
			label = step.Do
		}
		if aborted || ctx.Err() != nil {
			note := "an earlier step failed"
			if ctx.Err() != nil {
				note = r.interruption(ctx)
			}
			r.run.Steps = append(r.run.Steps, StepReport{Phase: name, Index: i, Name: label, Do: step.Do, Status: Skipped, Message: note})
			continue
		}
		report := r.step(ctx, name, i, step)
		r.run.Steps = append(r.run.Steps, report)
		if report.Status == Failed {
			failed = true
			r.fail(Failure{Phase: name, Step: i, Name: label, Message: report.Message, Expected: report.Expected, Actual: report.Actual})
			aborted = !step.ContinueOnFailure && name != "teardown"
		}
	}
	return failed
}

func (r *runner) interruption(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Sprintf("the scenario deadline of %ds was reached", int(r.timeoutSec()))
	}
	return "the run was cancelled"
}

func (r *runner) timeoutSec() float64 {
	if r.sc.TimeoutSec == 0 {
		return defaultTimeout
	}
	return float64(r.sc.TimeoutSec)
}

type stepFailure struct{ message, expected, actual string }

func (e *stepFailure) Error() string { return e.message }

// step runs one step with its retries and records it in the timeline.
func (r *runner) step(ctx context.Context, phase string, index int, step Step) StepReport {
	label := step.Name
	if label == "" {
		label = step.Do
	}
	report := StepReport{Phase: phase, Index: index, Name: label, Do: step.Do}
	started := time.Now()
	resolved, err := resolveStep(step, r.vars)
	attempts := 1
	if err == nil && resolved.Retry != nil {
		attempts += resolved.Retry.Times
	}
	var cursor uint64
	for attempt := 1; ; attempt++ {
		report.Attempts = attempt
		if err == nil {
			cursor = r.f.env.Timeline.Cursor()
			err = r.attempt(ctx, resolved, cursor, &report)
		}
		if err == nil || attempt >= attempts || ctx.Err() != nil {
			break
		}
		delay := 500 * time.Millisecond
		if resolved.Retry.DelayMs > 0 {
			delay = time.Duration(resolved.Retry.DelayMs) * time.Millisecond
		}
		select {
		case <-time.After(delay):
			err = nil
		case <-ctx.Done():
		}
	}
	report.DurationMs = time.Since(started).Milliseconds()
	report.Status = Passed
	if err != nil {
		report.Status = Failed
		var failure *stepFailure
		if errors.As(err, &failure) {
			report.Message, report.Expected, report.Actual = failure.message, failure.expected, failure.actual
		} else {
			report.Message = live.AsError(err).Message
		}
		if ctx.Err() != nil {
			report.Message += " (" + r.interruption(ctx) + ")"
		}
		report.Around = r.f.around(cursor)
	}
	switch {
	case step.Capture != nil && *step.Capture:
		r.capture(ctx, fmt.Sprintf("%s %d %s", phase, index+1, label), false)
	case step.Capture == nil && report.Status == Failed && phase != "teardown":
		r.capture(ctx, fmt.Sprintf("failure: %s %d %s", phase, index+1, label), false)
	}
	r.f.env.Timeline.Append(live.Entry{Source: live.SourceAgent, Kind: live.KindAction, Name: "scenario.step",
		Text: fmt.Sprintf("%s: %s %d %s: %s", r.sc.Name, phase, index+1, label, report.Status),
		Data: mustJSON(map[string]any{"scenario": r.sc.Name, "phase": phase, "step": index + 1, "status": report.Status, "durationMs": report.DurationMs})})
	return report
}

// attempt runs the action and every check of the step once.
func (r *runner) attempt(ctx context.Context, step Step, cursor uint64, report *StepReport) error {
	tl := r.f.env.Timeline
	var result any
	if step.Do != "" {
		args, err := json.Marshal(r.withClient(step))
		if err != nil {
			return err
		}
		raw, callErr := r.f.env.Registry.Call(ctx, step.Do, args)
		switch {
		case step.ExpectError != "":
			if callErr == nil {
				return &stepFailure{fmt.Sprintf("%s succeeded but an error was expected", step.Do), "error " + step.ExpectError, "success"}
			}
			failure := live.AsError(callErr)
			if failure.Code != step.ExpectError {
				return &stepFailure{fmt.Sprintf("%s failed with another error", step.Do), "error " + step.ExpectError, failure.Error()}
			}
			result, _ = normalize(failure)
		case callErr != nil:
			return &stepFailure{message: fmt.Sprintf("%s failed: %v", step.Do, callErr), expected: "success", actual: callErr.Error()}
		default:
			var err error
			if result, err = normalize(raw); err != nil {
				return err
			}
		}
		report.Result = preview(result)
		if step.Save != "" {
			r.vars[step.Save] = result
		}
	}
	var subject any = r.vars
	if step.Do != "" {
		subject = result
	}
	for _, c := range step.Expect {
		ok, actual, err := c.Check(subject)
		if err != nil {
			return err
		}
		if !ok {
			return &stepFailure{message: "expectation not met: " + c.String(), expected: c.String(), actual: actual}
		}
	}
	if step.WaitFor != nil {
		within := seconds(step.WaitFor.WithinSec, defaultWithinSec)
		entry, err := awaitEntry(ctx, tl, cursor, step.WaitFor.EntryMatch, within)
		if err != nil {
			if live.AsError(err).Code == live.CodeTimeout && ctx.Err() == nil {
				return &stepFailure{message: "the awaited entry did not appear", expected: "entry " + step.WaitFor.EntryMatch.String() + " within " + within.String(), actual: "none"}
			}
			return err
		}
		report.Entry = viewOf(entry)
		cursor = entry.Seq
		if step.Save != "" {
			value, _ := normalize(entry)
			if step.Do == "" {
				r.vars[step.Save] = value
			} else {
				r.vars[step.Save+"_entry"] = value
			}
		}
	}
	if step.ExpectNo != nil {
		period := seconds(step.ExpectNo.ForSec, defaultForSec)
		if err := awaitNone(ctx, tl, cursor, step.ExpectNo.EntryMatch, period); err != nil {
			if live.AsError(err).Code == live.CodeFailed {
				return &stepFailure{message: err.Error(), expected: "no entry " + step.ExpectNo.EntryMatch.String() + " for " + period.String(), actual: live.AsError(err).Message}
			}
			return err
		}
	}
	return nil
}

// withClient adds the scenario's client to actions that accept one.
func (r *runner) withClient(step Step) map[string]any {
	with := map[string]any{}
	for k, v := range step.With {
		with[k] = v
	}
	if _, set := with["client"]; !set && r.sc.Client != "" && acceptsClient(r.actions[step.Do]) {
		with["client"] = r.sc.Client
	}
	return with
}

func acceptsClient(action live.Action) bool {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(action.Input, &schema)
	_, ok := schema.Properties["client"]
	return ok
}

// resolveStep interpolates every string of the step with the current variables.
func resolveStep(step Step, vars map[string]any) (Step, error) {
	var generic any
	if data, err := json.Marshal(step); err != nil {
		return step, err
	} else if err = json.Unmarshal(data, &generic); err != nil {
		return step, err
	}
	resolved, err := interpolate(generic, vars)
	if err != nil {
		return step, err
	}
	data, err := json.Marshal(resolved)
	if err != nil {
		return step, err
	}
	var out Step
	return out, live.Decode(data, &out)
}

func mustJSON(value any) json.RawMessage {
	data, _ := json.Marshal(value)
	return data
}

// capture takes a screenshot through game.capture when it is registered. A
// missing capture is noted and never fails the run.
func (r *runner) capture(ctx context.Context, label string, scenarioLevel bool) {
	if len(r.run.Captures) >= maxCaptures || ctx.Err() != nil {
		return
	}
	note := func(text string) { r.run.Captures = append(r.run.Captures, Capture{Label: label, Note: text}) }
	if !r.canShoot {
		if scenarioLevel {
			note(capturePNG + " is not available")
		}
		return
	}
	args := map[string]any{}
	if r.sc.Client != "" {
		args["client"] = r.sc.Client
	}
	data, _ := json.Marshal(args)
	result, err := r.f.env.Registry.Call(ctx, capturePNG, data)
	if err != nil {
		note("capture failed: " + live.AsError(err).Message)
		return
	}
	image, ok := result.(pngImage)
	if !ok {
		note("the capture result is not a PNG image")
		return
	}
	png, err := image.ImagePNG()
	if err != nil {
		note("capture failed: " + err.Error())
		return
	}
	r.run.Captures = append(r.run.Captures, Capture{Label: label, Bytes: len(png), data: png})
}
