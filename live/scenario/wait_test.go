package scenario

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

func code(err error) string {
	if err == nil {
		return ""
	}
	return live.AsError(err).Code
}

func TestWaitEntryFindsEntryAfterCursor(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	e.env.Timeline.Append(live.Entry{Kind: live.KindEvent, Name: "old"})
	go func() {
		time.Sleep(50 * time.Millisecond)
		e.env.Timeline.Append(live.Entry{Kind: live.KindEvent, Name: "garage:enter", Data: json.RawMessage(`{"vehicle":{"model":"adder","plate":"X"}}`)})
	}()
	result, err := e.call(t, "wait.entry", map[string]any{"name": "garage:enter", "dataMatch": map[string]any{"vehicle": map[string]any{"model": "adder"}}, "timeoutSec": 5})
	if err != nil {
		t.Fatal(err)
	}
	out := result.(map[string]any)
	if out["cursor"].(uint64) != out["entry"].(live.Entry).Seq {
		t.Fatalf("cursor %v", out)
	}
}

func TestWaitEntryHonoursExplicitCursorAndDataMatch(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	first := e.env.Timeline.Append(live.Entry{Kind: live.KindEvent, Name: "n", Data: json.RawMessage(`{"a":1}`)})
	e.env.Timeline.Append(live.Entry{Kind: live.KindEvent, Name: "n", Data: json.RawMessage(`{"a":2}`)})
	result, err := e.call(t, "wait.entry", map[string]any{"name": "n", "cursor": 0, "dataMatch": map[string]any{"a": 2}, "timeoutSec": 1})
	if err != nil || result.(map[string]any)["cursor"].(uint64) != first+1 {
		t.Fatalf("%v %v", result, err)
	}
	if _, err := e.call(t, "wait.entry", map[string]any{"name": "n", "cursor": first + 1, "timeoutSec": 1}); code(err) != live.CodeTimeout {
		t.Fatalf("an entry before the cursor must not count: %v", err)
	}
}

func TestWaitEntryAbsent(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	result, err := e.call(t, "wait.entry", map[string]any{"name": "boom", "absent": true, "timeoutSec": 1})
	if err != nil || result.(map[string]any)["absent"] != true {
		t.Fatalf("%v %v", result, err)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		e.env.Timeline.Append(live.Entry{Name: "boom", Text: "it happened"})
	}()
	_, err = e.call(t, "wait.entry", map[string]any{"name": "boom", "absent": true, "timeoutSec": 5})
	if code(err) != live.CodeFailed {
		t.Fatalf("an unexpected entry must fail: %v", err)
	}
	mustContain(t, err.Error(), "it happened")
}

func TestWaitEntryValidation(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	for _, args := range []map[string]any{{"pattern": "("}, {"timeoutSec": 9999}, {"bogus": 1}} {
		if _, err := e.call(t, "wait.entry", args); code(err) != live.CodeInvalid {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestWaitUntilPollsUntilConditionsHold(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	result, err := e.call(t, "wait.until", map[string]any{
		"action": "test.state", "intervalMs": 20, "timeoutSec": 5,
		"conditions": []any{map[string]any{"path": "n", "op": "gte", "value": 3}, map[string]any{"path": "list", "op": "contains", "value": "b"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	value := result.(map[string]any)["value"].(map[string]any)
	if value["n"].(float64) != 3 {
		t.Fatalf("%v", value)
	}
}

func TestWaitUntilTimeoutShowsLastValue(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	_, err := e.call(t, "wait.until", map[string]any{
		"action": "test.state", "intervalMs": 100, "timeoutSec": 1,
		"conditions": []any{map[string]any{"path": "n", "op": "gt", "value": 1000}},
	})
	if code(err) != live.CodeTimeout {
		t.Fatalf("%v", err)
	}
	mustContain(t, err.Error(), "n gt 1000", `"list":["a","b"]`)
}

func TestWaitUntilRefusesActionsThatChangeThings(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	cond := []any{map[string]any{"op": "exists"}}
	for _, action := range []string{"test.echo", "wait.entry"} {
		if _, err := e.call(t, "wait.until", map[string]any{"action": action, "conditions": cond}); code(err) != live.CodeNotAllowed {
			t.Errorf("%s: %v", action, err)
		}
	}
	if _, err := e.call(t, "wait.until", map[string]any{"action": "nope.nope", "conditions": cond}); code(err) != live.CodeNotFound {
		t.Error(err)
	}
	if _, err := e.call(t, "wait.until", map[string]any{"action": "test.state", "conditions": []any{map[string]any{"op": "like"}}}); code(err) != live.CodeInvalid {
		t.Errorf("bad operator: %v", err)
	}
}

func TestWaitUntilKeepsPollingThroughTransientErrors(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	calls := 0
	e.env.Registry.Add(live.Action{Name: "test.sometimes", ReadOnly: true, Input: schema(``), Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
		calls++
		if calls < 3 {
			return nil, live.Errorf(live.CodeUnavailable, "server down")
		}
		return map[string]any{"up": true}, nil
	}})
	if _, err := e.call(t, "wait.until", map[string]any{"action": "test.sometimes", "intervalMs": 20, "conditions": []any{map[string]any{"path": "up", "op": "equals", "value": true}}}); err != nil {
		t.Fatal(err)
	}
}
