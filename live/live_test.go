package live

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseConfigRefusesUnsafeTargets(t *testing.T) {
	for name, tc := range map[string]struct{ config, want string }{
		"production":       {`{"environment":"production"}`, "development"},
		"clear text token": {`{"environment":"development","companion":{"url":"http://203.0.113.4:30120/lugo_companion"}}`, "https"},
		"unknown field":    {`{"environment":"development","tokn":1}`, "unknown field"},
		"escaping dir":     {`{"environment":"development","scenarioDir":"../x"}`, "relative"},
		"bad identifier":   {`{"environment":"development","clients":[{"name":"a","identifier":"me"}]}`, "identifier"},
		"missing provider": {`{"environment":"development","server":{"provider":"txadmin"}}`, "required"},
		"trailing data":    {`{"environment":"development"}{}`, "single"},
	} {
		if _, err := ParseConfig([]byte(tc.config)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", name, err, tc.want)
		}
	}
	c, err := ParseConfig([]byte(`{"environment":"development","server":{"address":"127.0.0.1:30120"},"clients":[{"name":"me","identifier":"license:1"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Companion.URL != "http://127.0.0.1:30120/lugo_companion" || c.Clients[0].DevToolsURL != "http://127.0.0.1:13172" {
		t.Fatalf("defaults = %+v", c)
	}
	if c, err := ParseConfig([]byte(`{"environment":"development","server":{"address":"203.0.113.4:30120"}}`)); err != nil || c.Companion.URL != "" {
		t.Fatalf("a remote server must not get a clear text default: %+v, %v", c, err)
	}
	if _, err := c.Client("other"); AsError(err).Code != CodeNotAllowed {
		t.Fatalf("undeclared client: %v", err)
	}
}

func TestConfigToolsFilter(t *testing.T) {
	c := Config{Tools: []string{"player", "server.command"}}
	for action, want := range map[string]bool{"player.move": true, "server.command": true, "server.kill": false, "live.stop": true} {
		if c.Exposes(action) != want {
			t.Errorf("Exposes(%s) = %v", action, !want)
		}
	}
	if !(&Config{}).Exposes("server.kill") {
		t.Error("an empty filter must expose everything")
	}
}

func TestTimelineWaitSeesEntriesAfterCursorOnly(t *testing.T) {
	timeline := NewTimeline()
	timeline.Append(Entry{Kind: KindLog, Text: "ready"})
	cursor := timeline.Cursor()
	match, _ := Match{Contains: "ready"}.Compile()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := timeline.Wait(ctx, cursor, match); AsError(err).Code != CodeTimeout {
		t.Fatalf("old entry matched: %v", err)
	}
	go timeline.Append(Entry{Kind: KindLog, Text: "ready again"})
	entry, err := timeline.Wait(context.Background(), cursor, match)
	if err != nil || entry.Text != "ready again" {
		t.Fatalf("entry = %+v, %v", entry, err)
	}
}

func TestTimelineRingKeepsOrder(t *testing.T) {
	timeline := NewTimeline()
	for range timelineCapacity + 5 {
		timeline.Append(Entry{Kind: KindLog})
	}
	found, next, dropped := timeline.Since(0, nil, 2)
	if !dropped || found[0].Seq != 6 || found[1].Seq != 7 || next != 7 {
		t.Fatalf("found %v next %d dropped %v", found, next, dropped)
	}
	if found, _, dropped = timeline.Since(timelineCapacity+4, nil, 0); dropped || len(found) != 1 {
		t.Fatalf("tail = %d entries, dropped %v", len(found), dropped)
	}
}

func testRegistry(limits LimitsConfig) *Registry {
	r := NewRegistry(limits, NewTimeline())
	input := json.RawMessage(`{"type":"object"}`)
	r.Add(
		Action{Name: "test.act", Input: input, Run: func(context.Context, json.RawMessage) (any, error) { return 1, nil }},
		Action{Name: "test.read", Input: input, ReadOnly: true, Run: func(context.Context, json.RawMessage) (any, error) { return 2, nil }},
		Action{Name: "test.block", Input: input, Run: func(ctx context.Context, _ json.RawMessage) (any, error) { <-ctx.Done(); return nil, ctx.Err() }},
		Action{Name: "test.panic", Input: input, Run: func(context.Context, json.RawMessage) (any, error) { panic("secret") }},
	)
	return r
}

func TestRegistryLimitsAndStop(t *testing.T) {
	r := testRegistry(LimitsConfig{MaxActions: 2, MaxRestarts: 1, MaxMinutes: 5, ActionTimeoutSec: 30})
	ctx := context.Background()
	released := false
	r.OnStop(func() { released = true })
	done := make(chan error, 1)
	go func() { _, err := r.Call(ctx, "test.block", nil); done <- err }()
	for r.Usage().Actions == 0 {
		time.Sleep(time.Millisecond)
	}
	r.Stop("hotkey")
	if err := <-done; AsError(err).Code != CodeStopped || !released {
		t.Fatalf("running action: %v, released %v", err, released)
	}
	if _, err := r.Call(ctx, "test.act", nil); AsError(err).Code != CodeStopped {
		t.Fatalf("stopped registry accepted an action: %v", err)
	}
	if _, err := r.Call(ctx, "test.read", nil); err != nil {
		t.Fatalf("read after stop: %v", err)
	}
	r.Resume()
	for range 2 {
		if _, err := r.Call(ctx, "test.act", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Call(ctx, "test.act", nil); AsError(err).Code != CodeStopped {
		t.Fatalf("limit not enforced: %v", err)
	}
}

func TestStopEndsRunningReads(t *testing.T) {
	r := NewRegistry(LimitsConfig{MaxActions: 9, MaxMinutes: 5}, NewTimeline())
	running := make(chan struct{})
	r.Add(Action{Name: "test.wait", Input: json.RawMessage(`{"type":"object"}`), ReadOnly: true, Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
		close(running)
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	done := make(chan error, 1)
	go func() { _, err := r.Call(context.Background(), "test.wait", nil); done <- err }()
	<-running
	r.Stop("")
	if err := <-done; AsError(err).Code != CodeStopped {
		t.Fatalf("a running wait ignored the stop: %v", err)
	}
}

func TestRegistryHidesPanicValue(t *testing.T) {
	r := testRegistry(LimitsConfig{MaxActions: 9, MaxMinutes: 5, ActionTimeoutSec: 5})
	if _, err := r.Call(context.Background(), "test.panic", nil); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("error = %v", err)
	}
}

func TestConfigIsFoundInHomeOnlyWhenNotTurnedOff(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(ConfigEnv, "")
	if c, err := LoadConfig(); c != nil || err != nil {
		t.Fatalf("without a file: %v, %v", c, err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".lugo"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".lugo", "live.json"), []byte(`{"environment":"development"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := LoadConfig(); c == nil || err != nil {
		t.Fatalf("the file of the guided setup is ignored: %v, %v", c, err)
	}
	t.Setenv(ConfigEnv, ConfigOff)
	if c, err := LoadConfig(); c != nil || err != nil {
		t.Fatalf("turned off: %v, %v", c, err)
	}
}
