package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

func newEnv(t *testing.T, limits live.LimitsConfig) *live.Env {
	t.Helper()
	timeline := live.NewTimeline()
	env := &live.Env{
		Config:   &live.Config{Server: live.ServerConfig{Provider: "process", Address: "127.0.0.1:30120"}, Clients: []live.ClientConfig{{Name: "me", Identifier: "license:secret"}}},
		Registry: live.NewRegistry(limits, timeline),
		Timeline: timeline,
		Context:  context.Background(),
	}
	if err := Register(env); err != nil {
		t.Fatal(err)
	}
	return env
}

func call(t *testing.T, env *live.Env, name, args string, out any) error {
	t.Helper()
	return env.CallAs(context.Background(), name, json.RawMessage(args), out)
}

func TestStatusProbesOnlyReadOnlyActionsAndHidesIdentifiers(t *testing.T) {
	env := newEnv(t, live.LimitsConfig{MaxActions: 5, MaxRestarts: 1, MaxMinutes: 5, ActionTimeoutSec: 5})
	env.Registry.Add(
		live.Action{Name: "server.status", ReadOnly: true, Input: json.RawMessage(`{"type":"object"}`), Run: func(context.Context, json.RawMessage) (any, error) { return "up", nil }},
		live.Action{Name: "companion.status", ReadOnly: true, Input: json.RawMessage(`{"type":"object"}`), Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
			return nil, live.Errorf(live.CodeUnavailable, "no companion")
		}},
		// Not read-only: probing it would count as an action.
		live.Action{Name: "game.status", Input: json.RawMessage(`{"type":"object"}`), Run: func(context.Context, json.RawMessage) (any, error) {
			t.Error("probed a changing action")
			return nil, nil
		}},
	)
	var got Status
	if err := call(t, env, "live.status", `{}`, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Probes) != 2 || !got.Probes[0].OK || got.Probes[1].Code != live.CodeUnavailable {
		t.Fatalf("probes = %+v", got.Probes)
	}
	if got.Usage.MaxActions != 5 || len(got.Clients) != 1 || got.Clients[0].Name != "me" {
		t.Fatalf("status = %+v", got)
	}
	encoded, _ := json.Marshal(got)
	if strings.Contains(string(encoded), "license:secret") {
		t.Fatal("status leaked a client identifier")
	}
}

func TestStatusDoesNotCallAStoppedTargetOK(t *testing.T) {
	env := newEnv(t, live.LimitsConfig{MaxActions: 5, MaxMinutes: 5, ActionTimeoutSec: 5})
	answers := map[string]any{
		"server.status":    map[string]any{"reachable": false},
		"companion.status": map[string]any{"reachable": false, "error": live.Errorf(live.CodeNotAllowed, "bad token")},
		"game.status":      map[string]any{"running": false, "console": map[string]any{"reachable": true}},
	}
	for name, answer := range answers {
		env.Registry.Add(live.Action{Name: name, ReadOnly: true, Input: json.RawMessage(`{"type":"object"}`), Run: func(context.Context, json.RawMessage) (any, error) { return answer, nil }})
	}
	var got Status
	if err := call(t, env, "live.status", `{}`, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Probes) < 3 {
		t.Fatalf("probes = %+v", got.Probes)
	}
	for _, p := range got.Probes {
		want := live.CodeUnavailable
		if p.Name == "companion" {
			want = live.CodeNotAllowed
		}
		if p.OK || p.Code != want || p.Message == "" {
			t.Errorf("probe = %+v", p)
		}
	}
}

func TestStatusProbeIsBounded(t *testing.T) {
	env := newEnv(t, live.LimitsConfig{MaxActions: 5, MaxRestarts: 1, MaxMinutes: 5, ActionTimeoutSec: 60})
	env.Registry.Add(live.Action{Name: "server.status", ReadOnly: true, Input: json.RawMessage(`{"type":"object"}`), Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	probeTimeout = 50 * time.Millisecond
	t.Cleanup(func() { probeTimeout = 3 * time.Second })
	started := time.Now()
	var got Status
	if err := call(t, env, "live.status", `{}`, &got); err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > 2*probeTimeout || got.Probes[0].Code != live.CodeTimeout {
		t.Fatalf("probe = %+v after %v", got.Probes[0], time.Since(started))
	}
}

func TestStopWorksAfterLimitsAndWhileStopped(t *testing.T) {
	env := newEnv(t, live.LimitsConfig{MaxActions: 1, MaxRestarts: 1, MaxMinutes: 5, ActionTimeoutSec: 5})
	env.Registry.Add(live.Action{Name: "x.work", Input: json.RawMessage(`{"type":"object"}`), Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	done := make(chan error, 1)
	go func() { done <- call(t, env, "x.work", `{}`, nil) }()
	for env.Registry.Usage().Actions == 0 {
		time.Sleep(time.Millisecond)
	}
	var stopped map[string]any
	if err := call(t, env, "live.stop", `{"reason":"enough"}`, &stopped); err != nil || stopped["reason"] != "enough" {
		t.Fatalf("stop = %v, %v", stopped, err)
	}
	if err := <-done; live.AsError(err).Code != live.CodeStopped {
		t.Fatalf("running action: %v", err)
	}
	if err := call(t, env, "live.stop", `{}`, &stopped); err != nil || stopped["reason"] != "enough" {
		t.Fatalf("second stop = %v, %v", stopped, err)
	}
	if err := call(t, env, "x.work", `{}`, nil); live.AsError(err).Code != live.CodeStopped {
		t.Fatalf("after stop: %v", err)
	}
	if err := call(t, env, "live.timeline", `{}`, nil); err != nil {
		t.Fatalf("timeline after stop: %v", err)
	}
}

func TestTimelinePagingTailAndFilters(t *testing.T) {
	env := newEnv(t, live.LimitsConfig{MaxActions: 5, MaxRestarts: 1, MaxMinutes: 5, ActionTimeoutSec: 5})
	for _, text := range []string{"a", "b", "c", "d", "e"} {
		env.Timeline.Append(live.Entry{Source: live.SourceServer, Kind: live.KindLog, Text: text})
	}
	env.Timeline.Append(live.Entry{Source: live.SourceClient, Kind: live.KindError, Text: "boom"})
	var page Page
	if err := call(t, env, "live.timeline", `{"source":"server","limit":2}`, &page); err != nil || len(page.Entries) != 2 || page.Next != 2 {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	if err := call(t, env, "live.timeline", `{"source":"server","limit":10,"cursor":2}`, &page); err != nil || len(page.Entries) != 3 || page.Entries[0].Text != "c" {
		t.Fatalf("second page = %+v, %v", page, err)
	}
	if err := call(t, env, "live.timeline", `{"tail":2}`, &page); err != nil || len(page.Entries) != 2 || page.Entries[0].Text != "e" || page.Next != 6 {
		t.Fatalf("tail = %+v, %v", page, err)
	}
	if err := call(t, env, "live.timeline", `{"kind":"error","pattern":"^bo+m$"}`, &page); err != nil || len(page.Entries) != 1 {
		t.Fatalf("filter = %+v, %v", page, err)
	}
	if err := call(t, env, "live.timeline", `{"pattern":"("}`, &page); live.AsError(err).Code != live.CodeInvalid {
		t.Fatalf("bad pattern: %v", err)
	}
	if err := call(t, env, "live.timeline", `{"kind":"none"}`, &page); err != nil || page.Entries == nil || len(page.Entries) != 0 {
		t.Fatalf("empty = %+v, %v", page, err)
	}
}

func TestTimelineBoundsOutputAndResumesFromReturnedCursor(t *testing.T) {
	env := newEnv(t, live.LimitsConfig{MaxActions: 5, MaxRestarts: 1, MaxMinutes: 5, ActionTimeoutSec: 5})
	big := strings.Repeat("x", 8<<10)
	for range 100 {
		env.Timeline.Append(live.Entry{Kind: live.KindLog, Text: big})
	}
	var page Page
	if err := call(t, env, "live.timeline", `{"limit":500}`, &page); err != nil {
		t.Fatal(err)
	}
	if !page.Truncated || len(page.Entries) >= 100 || page.Next != page.Entries[len(page.Entries)-1].Seq {
		t.Fatalf("truncated=%v entries=%d next=%d", page.Truncated, len(page.Entries), page.Next)
	}
	if err := call(t, env, "live.timeline", `{"tail":500}`, &page); err != nil || !page.Truncated || page.Entries[len(page.Entries)-1].Seq != 100 {
		t.Fatalf("tail truncated=%v, %v", page.Truncated, err)
	}
}
