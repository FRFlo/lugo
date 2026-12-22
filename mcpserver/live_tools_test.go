package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type testShot struct{ Name string }

func (testShot) ImagePNG() ([]byte, error) { return []byte("\x89PNG"), nil }

type liveFixture struct {
	env     *live.Env
	session *mcp.ClientSession
	mu      sync.Mutex
	updates []mcp.ProgressNotificationParams
}

func newLiveFixture(t *testing.T) *liveFixture {
	t.Helper()
	timeline := live.NewTimeline()
	env := &live.Env{Config: &live.Config{}, Registry: live.NewRegistry(live.LimitsConfig{MaxActions: 100, MaxRestarts: 5, MaxMinutes: 5, ActionTimeoutSec: 5}, timeline), Timeline: timeline, Context: t.Context()}
	object := json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`)
	env.Registry.Add(
		live.Action{Name: "test.step", Input: object, Run: func(context.Context, json.RawMessage) (any, error) { return map[string]int{"n": 1}, nil }},
		live.Action{Name: "test.chain", Input: object, Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
			for range 2 {
				if _, err := env.Registry.Call(ctx, "test.step", nil); err != nil {
					return nil, err
				}
			}
			return []int{1, 2}, nil
		}},
		live.Action{Name: "test.shot", ReadOnly: true, Input: object, Run: func(context.Context, json.RawMessage) (any, error) { return testShot{"a"}, nil }},
		live.Action{Name: "test.big", ReadOnly: true, Input: object, Run: func(context.Context, json.RawMessage) (any, error) {
			return map[string]string{"text": strings.Repeat("x", maxLiveText+10)}, nil
		}},
		live.Action{Name: "test.fail", ReadOnly: true, Input: object, Run: func(context.Context, json.RawMessage) (any, error) {
			return nil, live.Errorf(live.CodeNotFound, "nothing").WithHint("look elsewhere")
		}},
		live.Action{Name: "test.wait", ReadOnly: true, Timeout: -1, Input: object, Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}},
		live.Action{Name: "live.stop", ReadOnly: true, Input: object, Run: func(context.Context, json.RawMessage) (any, error) {
			env.Registry.Stop("test")
			return map[string]bool{"stopped": true}, nil
		}},
	)
	s := &server{}
	m := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	s.registerLiveActions(m, env)
	f := &liveFixture{env: env}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := m.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.updates = append(f.updates, *req.Params)
		},
	})
	if f.session, err = client.Connect(t.Context(), clientTransport, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.session.Close() })
	return f
}

func (f *liveFixture) call(t *testing.T, ctx context.Context, tool string, token any) *mcp.CallToolResult {
	t.Helper()
	params := &mcp.CallToolParams{Name: tool, Arguments: map[string]any{}}
	if token != nil {
		params.SetProgressToken(token)
	}
	result, err := f.session.CallTool(ctx, params)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	return result
}

func TestLiveToolsExposeAnnotationsAndLocalizedDescriptions(t *testing.T) {
	f := newLiveFixture(t)
	tools, err := f.session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*mcp.Tool{}
	for _, tool := range tools.Tools {
		byName[tool.Name] = tool
	}
	if tool := byName["lugo_test_shot"]; tool == nil || !tool.Annotations.ReadOnlyHint || !*tool.Annotations.OpenWorldHint {
		t.Fatalf("lugo_test_shot = %+v", tool)
	}
	if tool := byName["lugo_test_step"]; tool == nil || tool.Annotations.ReadOnlyHint || *tool.Annotations.DestructiveHint {
		t.Fatalf("lugo_test_step = %+v", tool)
	}
}

func TestLiveResultShapes(t *testing.T) {
	f := newLiveFixture(t)
	ctx := t.Context()
	if r := f.call(t, ctx, "lugo_test_step", nil); r.IsError || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, `"n":1`) || r.StructuredContent == nil {
		t.Fatalf("object result = %+v", r)
	}
	if r := f.call(t, ctx, "lugo_test_chain", nil); r.IsError || !strings.Contains(string(mustMarshal(r.StructuredContent)), `"result":[1,2]`) {
		t.Fatalf("array result = %+v", r)
	}
	if r := f.call(t, ctx, "lugo_test_shot", nil); len(r.Content) != 2 || r.Content[1].(*mcp.ImageContent).MIMEType != "image/png" || string(r.Content[1].(*mcp.ImageContent).Data) != "\x89PNG" {
		t.Fatalf("image result = %+v", r)
	}
	r := f.call(t, ctx, "lugo_test_big", nil)
	text := r.Content[0].(*mcp.TextContent).Text
	if r.IsError || len(text) > maxLiveText+500 || !strings.Contains(string(mustMarshal(r.StructuredContent)), `"truncated":true`) {
		t.Fatalf("big result: error=%v len=%d structured=%v", r.IsError, len(text), r.StructuredContent)
	}
	r = f.call(t, ctx, "lugo_test_fail", nil)
	var failure live.Error
	if err := json.Unmarshal(mustMarshal(r.StructuredContent), &failure); err != nil || !r.IsError || failure.Code != live.CodeNotFound || failure.Hint != "look elsewhere" {
		t.Fatalf("failure = %+v (%v)", r, failure)
	}
}

func mustMarshal(value any) []byte { data, _ := json.Marshal(value); return data }

func TestLiveProgressFollowsActionEntries(t *testing.T) {
	f := newLiveFixture(t)
	f.call(t, t.Context(), "lugo_test_chain", "token-1")
	deadline := time.Now().Add(2 * time.Second)
	for {
		f.mu.Lock()
		count := len(f.updates)
		f.mu.Unlock()
		if count >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.updates) < 2 || f.updates[0].ProgressToken != "token-1" || f.updates[1].Progress <= f.updates[0].Progress || !strings.Contains(f.updates[0].Message, "test.step") {
		t.Fatalf("updates = %+v", f.updates)
	}
}

func TestLiveClientCancellationAndStopEndWaits(t *testing.T) {
	f := newLiveFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := f.session.CallTool(ctx, &mcp.CallToolParams{Name: "lugo_test_wait", Arguments: map[string]any{}})
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("client cancellation did not end the call")
	}

	waiting := make(chan *mcp.CallToolResult, 1)
	go func() {
		result, _ := f.session.CallTool(t.Context(), &mcp.CallToolParams{Name: "lugo_test_wait", Arguments: map[string]any{}})
		waiting <- result
	}()
	time.Sleep(50 * time.Millisecond)
	if r := f.call(t, t.Context(), "lugo_live_stop", nil); r.IsError {
		t.Fatalf("stop = %+v", r)
	}
	select {
	case result := <-waiting:
		if result == nil || !result.IsError || !strings.Contains(result.Content[0].(*mcp.TextContent).Text, live.CodeStopped) {
			t.Fatalf("waiting call = %+v", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stop did not end a read-only wait")
	}
}
