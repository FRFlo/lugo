package scenario

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

func TestScenarioPassesWithTypedVariablesAndRace(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	summary := e.run(t, `{
	  "name":"garage","resources":["garage"],"variables":{"count":3,"plate":"ABC"},
	  "setup":[{"do":"test.echo","with":{"value":"setup"}}],
	  "steps":[
	    {"name":"fire","do":"test.fire","with":{"name":"garage:enter"},"save":"fired",
	     "expect":[{"path":"fired","op":"equals","value":"garage:enter"}],
	     "waitFor":{"kind":"event","name":"garage:enter","dataMatch":{"player":{"id":7}},"withinSec":2}},
	    {"do":"test.echo","with":{"value":"${count}","text":"plate-${plate}"},"save":"echoed","expect":[{"path":"value","op":"equals","value":3},{"path":"text","op":"equals","value":"plate-ABC"}]},
	    {"name":"assert variables","expect":[{"path":"echoed.value","op":"gt","value":2}]},
	    {"name":"entry of the fire step","do":"test.fire","with":{"name":"again"},"waitFor":{"name":"again"},"save":"fired2"},
	    {"expect":[{"path":"fired2_entry.name","op":"equals","value":"again"}]}
	  ],
	  "teardown":[{"do":"test.echo","with":{"value":"teardown"}}]}`)
	if summary.Verdict != Passed || summary.Failure != nil {
		t.Fatalf("%+v %+v", summary, summary.Failure)
	}
	if summary.Steps.Passed != 7 {
		t.Fatalf("%+v", summary.Steps)
	}
	log := strings.Join(e.world.log(), "|")
	mustContain(t, log, `"value":3`, `"text":"plate-ABC"`, `"value":"teardown"`)
	report := readJSON(t, summary.Report)
	if report.Verdict != Passed || len(report.Runs) != 1 {
		t.Fatalf("%+v", report)
	}
	if _, err := os.Stat(summary.HTML); err != nil {
		t.Fatal(err)
	}
	// Each step is announced in the timeline.
	entries, _, _ := e.env.Timeline.Since(0, func(en live.Entry) bool { return en.Name == "scenario.step" }, 0)
	if len(entries) != 7 {
		t.Fatalf("%d progress entries", len(entries))
	}
}

func TestFailureSkipsStepsRunsTeardownAndExplains(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	e.env.Timeline.Append(live.Entry{Source: live.SourceServer, Kind: live.KindLog, Text: "before the scenario"})
	summary := e.run(t, `{"name":"broken",
	  "steps":[
	    {"name":"ok","do":"test.echo","with":{"value":1}},
	    {"name":"wrong <b>value</b>","do":"test.echo","with":{"value":1},"expect":[{"path":"value","op":"equals","value":2}]},
	    {"name":"never","do":"test.echo","with":{"value":"never"}}],
	  "teardown":[{"do":"test.echo","with":{"value":"cleanup"}}]}`)
	if summary.Verdict != Failed || summary.Failure == nil {
		t.Fatalf("%+v", summary)
	}
	f := summary.Failure
	if f.Phase != "steps" || f.Step != 1 || f.Expected != "value equals 2" || f.Actual != "1" {
		t.Fatalf("%+v", f)
	}
	log := strings.Join(e.world.log(), "|")
	if strings.Contains(log, "never") || !strings.Contains(log, "cleanup") {
		t.Fatalf("%s", log)
	}
	if summary.Steps != (stepCounts{Passed: 2, Failed: 1, Skipped: 1}) {
		t.Fatalf("%+v", summary.Steps)
	}
	report := readJSON(t, summary.Report)
	if len(report.Runs[0].Steps[1].Around) == 0 {
		t.Fatal("a failure comes with the entries around it")
	}
	page, _ := os.ReadFile(summary.HTML)
	html := string(page)
	if strings.Contains(html, "<b>value</b>") || !strings.Contains(html, "wrong &lt;b&gt;value&lt;/b&gt;") {
		t.Fatal("report content must be escaped")
	}
	mustContain(t, html, "prefers-color-scheme", "Content-Security-Policy", "Expected")
}

func TestHTMLReportIsEscapedAndLocalized(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	e.f.locale = "fr"
	e.env.Timeline.Append(live.Entry{Kind: live.KindLog, Text: "x"})
	summary := e.run(t, `{"name":"xss","description":"<script>alert(1)</script>","steps":[
	  {"name":"<img src=x onerror=alert(2)>","do":"test.echo","with":{"value":"</pre><script>alert(3)</script>"},"expect":[{"path":"value","op":"equals","value":"nope"}]}]}`)
	page, _ := os.ReadFile(summary.HTML)
	html := string(page)
	for _, bad := range []string{"<script>alert", "<img src=x", "</pre><script"} {
		if strings.Contains(html, bad) {
			t.Fatalf("unescaped %q", bad)
		}
	}
	mustContain(t, html, `lang="fr"`, "Rapport de scénario", "Attendu", "Échec")
}

func TestTeardownRunsAfterCancellation(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	ctx, cancel := context.WithCancel(e.ctx)
	go func() {
		for len(e.world.log()) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	raw := json.RawMessage(`{"scenario":{"name":"cancel","steps":[{"do":"test.slow"},{"do":"test.echo","with":{"value":"after"}}],"teardown":[{"do":"test.echo","with":{"value":"cleanup"}}]}}`)
	result, err := e.env.Registry.Call(ctx, "scenario.run", raw)
	if err != nil {
		t.Fatal(err)
	}
	summary := result.(*Summary)
	if summary.Verdict != Cancelled {
		t.Fatalf("%+v", summary)
	}
	log := strings.Join(e.world.log(), "|")
	if !strings.Contains(log, "cleanup") || strings.Contains(log, "after") {
		t.Fatalf("%s", log)
	}
}

func TestEmergencyStopSkipsTeardown(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	go func() {
		for len(e.world.log()) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		e.env.Registry.Stop("user pressed stop")
	}()
	summary := e.run(t, `{"name":"stopped","steps":[{"do":"test.slow"}],"teardown":[{"do":"test.echo","with":{"value":"cleanup"}}]}`)
	if summary.Verdict != Cancelled {
		t.Fatalf("%+v", summary)
	}
	if strings.Contains(strings.Join(e.world.log(), "|"), "cleanup") {
		t.Fatal("nothing may act after a stop")
	}
	report := readJSON(t, summary.Report)
	last := report.Runs[0].Steps[len(report.Runs[0].Steps)-1]
	if last.Phase != "teardown" || last.Status != Skipped {
		t.Fatalf("%+v", last)
	}
}

func TestScenarioTimeoutIsBounded(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	summary := e.run(t, `{"name":"slowpoke","timeoutSec":1,"steps":[{"do":"test.slow"},{"do":"test.echo"}],"teardown":[{"do":"test.echo","with":{"value":"cleanup"}}]}`)
	if summary.Verdict != Failed {
		t.Fatalf("%+v", summary)
	}
	mustContain(t, summary.Failure.Message, "deadline of 1s")
	mustContain(t, strings.Join(e.world.log(), "|"), "cleanup")
}

func TestScriptErrorsOfTheResourcesFailTheRun(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	scenario := `{"name":"errs","resources":["garage"],"steps":[{"do":"test.fire","with":{"name":"x"}}]}`
	e.env.Registry.Add(live.Action{Name: "test.break", Input: schema(``), Run: func(context.Context, json.RawMessage) (any, error) {
		e.env.Timeline.Append(live.Entry{Source: live.SourceServer, Kind: live.KindError, Resource: "garage", Text: "attempt to index a nil value", File: "garage/server.lua", Line: 12})
		e.env.Timeline.Append(live.Entry{Source: live.SourceServer, Kind: live.KindError, Resource: "other", Text: "not ours"})
		return nil, nil
	}})
	broken := strings.Replace(scenario, `"steps":[`, `"steps":[{"do":"test.break"},`, 1)
	summary := e.run(t, broken)
	if summary.Verdict != Failed || len(summary.Errors) != 1 {
		t.Fatalf("%+v", summary)
	}
	mustContain(t, summary.Failure.Message, "garage", "garage/server.lua:12")
	if summary.Errors[0].Line != 12 {
		t.Fatalf("%+v", summary.Errors)
	}
	allowed := strings.Replace(broken, `"resources"`, `"allowErrors":true,"resources"`, 1)
	if summary := e.run(t, allowed); summary.Verdict != Passed || len(summary.Errors) != 1 {
		t.Fatalf("%+v", summary)
	}
}

func TestStepFeatures(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	for name, tc := range map[string]struct{ steps, verdict, message string }{
		"expectError matches":                 {`[{"do":"test.error","expectError":"not_found","expect":[{"path":"code","op":"equals","value":"not_found"}]}]`, Passed, ""},
		"expectError wrong":                   {`[{"do":"test.error","expectError":"timeout"}]`, Failed, "another error"},
		"expectError success":                 {`[{"do":"test.echo","expectError":"not_found"}]`, Failed, "succeeded"},
		"action error":                        {`[{"do":"test.error"}]`, Failed, "no such thing"},
		"retry succeeds":                      {`[{"do":"test.flaky","retry":{"times":2,"delayMs":1}}]`, Passed, ""},
		"unknown variable":                    {`[{"do":"test.echo","with":{"value":"${nope}"}}]`, Failed, "unknown variable"},
		"expectNo holds":                      {`[{"do":"test.echo","expectNo":{"name":"never","forSec":1}}]`, Passed, ""},
		"waitFor times out":                   {`[{"do":"test.echo","waitFor":{"name":"never","withinSec":1}}]`, Failed, "did not appear"},
		"expectNo violated":                   {`[{"do":"test.fire","with":{"name":"bad"},"expectNo":{"name":"bad","forSec":1}}]`, Failed, "unexpected entry"},
		"waitFor then expectNo only after it": {`[{"do":"test.fire","with":{"name":"once"},"waitFor":{"name":"once"},"expectNo":{"name":"once","forSec":1}}]`, Passed, ""},
	} {
		t.Run(name, func(t *testing.T) {
			summary := e.run(t, `{"name":"features","steps":`+tc.steps+`}`)
			if summary.Verdict != tc.verdict {
				t.Fatalf("%+v %+v", summary, summary.Failure)
			}
			if tc.message != "" {
				mustContain(t, summary.Failure.Message, tc.message)
			}
		})
	}
}

func TestContinueOnFailureStillFails(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	summary := e.run(t, `{"name":"c","steps":[{"do":"test.error","continueOnFailure":true},{"do":"test.echo","with":{"value":"second"}}]}`)
	if summary.Verdict != Failed || summary.Steps != (stepCounts{Passed: 1, Failed: 1}) {
		t.Fatalf("%+v", summary)
	}
	mustContain(t, strings.Join(e.world.log(), "|"), "second")
}

func TestSetupFailureSkipsStepsButNotTeardown(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	summary := e.run(t, `{"name":"s","setup":[{"do":"test.error"}],"steps":[{"do":"test.echo","with":{"value":"step"}}],"teardown":[{"do":"test.echo","with":{"value":"cleanup"}}]}`)
	log := strings.Join(e.world.log(), "|")
	if summary.Verdict != Failed || strings.Contains(log, "step") || !strings.Contains(log, "cleanup") {
		t.Fatalf("%+v %s", summary, log)
	}
}

func TestRepeatReportsFlakiness(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	summary := e.run(t, `{"name":"flaky","steps":[{"do":"test.flaky"}]}`, `"repeat":4`)
	if summary.Verdict != Flaky || summary.PassRate != 0.5 || summary.Runs != 4 {
		t.Fatalf("%+v", summary)
	}
	report := readJSON(t, summary.Report)
	if len(report.Runs) != 4 || report.Runs[0].Verdict != Passed || report.Runs[1].Verdict != Failed {
		t.Fatalf("%+v", report.Runs)
	}
	stable := e.run(t, `{"name":"stable","steps":[{"do":"test.echo"}]}`, `"repeat":3`)
	if stable.Verdict != Passed || stable.PassRate != 1 {
		t.Fatalf("%+v", stable)
	}
}

func TestCapturesAndMissingCapture(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	summary := e.run(t, `{"name":"shots","client":"main","steps":[{"do":"test.echo","capture":true},{"do":"test.error"}]}`)
	report := readJSON(t, summary.Report)
	var labels []string
	for _, c := range report.Runs[0].Captures {
		labels = append(labels, c.Label)
		if c.File == "" || c.Bytes == 0 {
			t.Fatalf("%+v", c)
		}
		if _, err := os.Stat(c.File); err != nil {
			t.Fatal(err)
		}
	}
	if len(labels) != 4 || labels[0] != "before" || !strings.HasPrefix(labels[2], "failure") || labels[3] != "after" {
		t.Fatalf("%v", labels)
	}
	page, _ := os.ReadFile(summary.HTML)
	mustContain(t, string(page), "data:image/png;base64,")
	// The client of the scenario reaches actions that accept one.
	mustContain(t, strings.Join(e.world.log(), "|"), `"client":"main"`)

	// Without the capture action nothing fails; the report says so.
	bare := newTestEnv(t)
	bare.env.Registry = live.NewRegistry(live.LimitsConfig{MaxActions: 100, MaxRestarts: 5, MaxMinutes: 5, ActionTimeoutSec: 5}, bare.env.Timeline)
	bare.env.Registry.Add(live.Action{Name: "test.echo", Input: schema(``), Run: func(context.Context, json.RawMessage) (any, error) { return nil, nil }})
	bare.f.add()
	summary = bare.run(t, `{"name":"nocap","steps":[{"do":"test.echo"}]}`)
	report = readJSON(t, summary.Report)
	if summary.Verdict != Passed || len(report.Runs[0].Captures) == 0 || !strings.Contains(report.Runs[0].Captures[0].Note, "not available") {
		t.Fatalf("%+v", report.Runs[0].Captures)
	}
}

func TestScenariosCannotRecurse(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	for _, do := range []string{"scenario.run", "change.verify", "change.plan", "scenario.save"} {
		_, err := e.call(t, "scenario.run", map[string]any{"scenario": map[string]any{"steps": []any{map[string]any{"do": do}}}})
		if code(err) != live.CodeInvalid {
			t.Errorf("%s: %v", do, err)
		}
	}
}

func TestValidation(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	for name, scenario := range map[string]string{
		"no steps":          `{}`,
		"empty step":        `{"steps":[{}]}`,
		"unknown action":    `{"steps":[{"do":"nope.nope"}]}`,
		"with without do":   `{"steps":[{"with":{},"expect":[{"op":"exists"}]}]}`,
		"bad operator":      `{"steps":[{"do":"test.echo","expect":[{"op":"like"}]}]}`,
		"near no tolerance": `{"steps":[{"do":"test.echo","expect":[{"op":"near","value":1}]}]}`,
		"bad regex":         `{"steps":[{"do":"test.echo","expect":[{"op":"matches","value":"("}]}]}`,
		"bad save":          `{"steps":[{"do":"test.echo","save":"a b"}]}`,
		"bad timeout":       `{"timeoutSec":99999,"steps":[{"do":"test.echo"}]}`,
		"bad match":         `{"steps":[{"waitFor":{"pattern":"("}}]}`,
		"huge wait":         `{"steps":[{"waitFor":{"withinSec":9999}}]}`,
		"bad retry":         `{"steps":[{"do":"test.echo","retry":{"times":50}}]}`,
		"bad name":          `{"name":"../x","steps":[{"do":"test.echo"}]}`,
		"bad variable":      `{"variables":{"a-b":1},"steps":[{"do":"test.echo"}]}`,
	} {
		_, err := e.env.Registry.Call(e.ctx, "scenario.run", json.RawMessage(`{"scenario":`+scenario+`}`))
		if code(err) != live.CodeInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.call(t, "scenario.run", map[string]any{}); code(err) != live.CodeInvalid {
		t.Errorf("nothing to run: %v", err)
	}
}

func TestOnlyOneRunAtATime(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.run(t, `{"name":"long","timeoutSec":1,"steps":[{"do":"test.slow"}]}`)
	}()
	for len(e.world.log()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	_, err := e.call(t, "scenario.run", map[string]any{"scenario": map[string]any{"steps": []any{map[string]any{"do": "test.echo"}}}})
	if code(err) != live.CodeUnavailable {
		t.Fatalf("%v", err)
	}
	<-done
}

func TestStepsCountAgainstTheRegistryLimits(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	before := e.env.Registry.Usage().Actions
	e.run(t, `{"name":"count","steps":[{"do":"test.echo"},{"do":"test.echo"},{"do":"test.state"}]}`)
	if got := e.env.Registry.Usage().Actions - before; got < 3 {
		t.Fatalf("a scenario run and its steps count, got %d", got)
	}
}

func TestReportsAreListedReadAndPruned(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	var last *Summary
	for i := 0; i < keptReports+3; i++ {
		last = e.run(t, `{"name":"many","steps":[{"do":"test.echo"}]}`)
		time.Sleep(2 * time.Millisecond)
	}
	result, err := e.call(t, "scenario.reports", map[string]any{"limit": keptReports})
	if err != nil {
		t.Fatal(err)
	}
	infos := result.(map[string]any)["reports"].([]reportInfo)
	if len(infos) != keptReports {
		t.Fatalf("%d reports kept", len(infos))
	}
	files, _ := os.ReadDir(strings.TrimSuffix(last.Report, last.ReportID+".json"))
	jsons := 0
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".json") {
			jsons++
		}
	}
	if jsons != keptReports {
		t.Fatalf("%d json files", jsons)
	}
	read, err := e.call(t, "scenario.report", map[string]any{"id": last.ReportID})
	if err != nil || !strings.Contains(string(read.(map[string]any)["report"].(json.RawMessage)), `"verdict": "passed"`) {
		t.Fatalf("%v %v", read, err)
	}
	for _, id := range []string{"../../etc/passwd", "x", last.ReportID + "/../x"} {
		if _, err := e.call(t, "scenario.report", map[string]any{"id": id}); code(err) != live.CodeInvalid {
			t.Errorf("%q: %v", id, err)
		}
	}
	if _, err := e.call(t, "scenario.report", map[string]any{"id": "20200101-000000-gone-abcdef"}); code(err) != live.CodeNotFound {
		t.Error(err)
	}
}

func TestSchemaMatchesTheStructs(t *testing.T) {
	var doc struct {
		Defs map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(schemaJSON, &doc); err != nil {
		t.Fatal(err)
	}
	keys := func(v any) map[string]bool {
		out := map[string]bool{}
		typ := reflect.TypeOf(v)
		for i := 0; i < typ.NumField(); i++ {
			out[strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]] = true
		}
		return out
	}
	for name, value := range map[string]any{"step": Step{}, "scenario": Scenario{}, "condition": Condition{}, "retry": Retry{}} {
		want := keys(value)
		for key := range doc.Defs[name].Properties {
			if !want[key] {
				t.Errorf("schema %s has a property %s the code does not know", name, key)
			}
			delete(want, key)
		}
		for key := range want {
			t.Errorf("schema %s misses %s", name, key)
		}
	}
	for _, action := range newTestEnv(t).env.Registry.Actions() {
		var schema map[string]any
		if err := json.Unmarshal(action.Input, &schema); err != nil || schema["type"] != "object" {
			t.Errorf("%s: %v", action.Name, err)
		}
	}
}

func TestWaitOnlyStepSeesEntriesAppendedWhileWaiting(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	go func() {
		time.Sleep(100 * time.Millisecond)
		e.env.Timeline.Append(live.Entry{Kind: live.KindEvent, Name: "later", Data: json.RawMessage(`{"ok":true}`)})
	}()
	summary := e.run(t, `{"name":"w","steps":[{"waitFor":{"name":"later","dataMatch":{"ok":true},"withinSec":3},"save":"seen"},{"expect":[{"path":"seen.name","op":"equals","value":"later"}]}]}`)
	if summary.Verdict != Passed {
		t.Fatalf("%+v %+v", summary, summary.Failure)
	}
}
