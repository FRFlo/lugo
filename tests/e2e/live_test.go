package e2e

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const liveToken = "e2e-companion-token-0123456789abcdef"

// liveClient speaks MCP over a process and keeps every response by id, so that
// a response is never lost when two calls overlap.
type liveClient struct {
	t         *testing.T
	p         *stdioProcess
	mu        sync.Mutex
	responses map[int]chan map[string]any
	next      int
}

func startLive(t *testing.T, config string) *liveClient {
	t.Helper()
	t.Setenv("LUGO_LIVE_CONFIG", config)
	t.Setenv("LUGO_E2E_COMPANION_TOKEN", liveToken)
	c := &liveClient{t: t, p: startProcess(t, binaryEnv(t, "LUGO_MCP_BIN"), "--mcp", copyFixture(t)), responses: map[int]chan map[string]any{}, next: 1}
	go func() {
		reader := bufio.NewReaderSize(c.p.stdout, 1<<20)
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				return
			}
			var message map[string]any
			if json.Unmarshal(line, &message) != nil || message["method"] != nil {
				continue
			}
			if id, ok := message["id"].(float64); ok {
				c.slot(int(id)) <- message
			}
		}
	}()
	c.request(map[string]any{"method": "initialize", "params": map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "lugo-e2e", "version": "1"},
	}})
	c.p.sendLine(t, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized", "params": map[string]any{}})
	return c
}

func (c *liveClient) slot(id int) chan map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.responses[id] == nil {
		c.responses[id] = make(chan map[string]any, 1)
	}
	return c.responses[id]
}

// send writes a request and returns the function that waits for its answer.
func (c *liveClient) send(request map[string]any) func(time.Duration) map[string]any {
	c.mu.Lock()
	id := c.next
	c.next++
	c.mu.Unlock()
	request["jsonrpc"], request["id"] = "2.0", id
	answer := c.slot(id)
	c.p.sendLine(c.t, request)
	return func(timeout time.Duration) map[string]any {
		select {
		case message := <-answer:
			return message
		case <-time.After(timeout):
			c.t.Fatalf("no answer to %v within %v", request["method"], timeout)
			return nil
		}
	}
}

func (c *liveClient) request(request map[string]any) map[string]any {
	c.t.Helper()
	return c.send(request)(10 * time.Second)
}

func (c *liveClient) startCall(tool string, arguments map[string]any) func(time.Duration) map[string]any {
	return c.send(map[string]any{"method": "tools/call", "params": map[string]any{"name": tool, "arguments": arguments}})
}

func (c *liveClient) call(tool string, arguments map[string]any) map[string]any {
	c.t.Helper()
	response := c.startCall(tool, arguments)(10 * time.Second)
	if response["error"] != nil {
		c.t.Fatalf("%s: protocol error %v", tool, response["error"])
	}
	return response["result"].(map[string]any)
}

func (c *liveClient) names(method, key string) map[string]bool {
	c.t.Helper()
	result := c.request(map[string]any{"method": method, "params": map[string]any{}})["result"].(map[string]any)
	names := map[string]bool{}
	for _, item := range result[key].([]any) {
		names[item.(map[string]any)["name"].(string)] = true
	}
	return names
}

func writeLiveConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "live.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeCompanion answers the companion protocol for any method.
func fakeCompanion(t *testing.T, requests *atomic.Int32) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+liveToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		requests.Add(1)
		var call struct{ ID string }
		_ = json.NewDecoder(r.Body).Decode(&call)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": call.ID, "ok": true, "result": map[string]any{}})
	}))
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://")
}

func TestLiveControlIsAbsentWithoutConfiguration(t *testing.T) {
	c := startLive(t, "")
	for name := range c.names("tools/list", "tools") {
		if strings.HasPrefix(name, "lugo_live_") {
			t.Fatalf("live tool %s listed without LUGO_LIVE_CONFIG", name)
		}
	}
	if !c.names("tools/list", "tools")["lugo_workspace"] {
		t.Fatal("static tools are missing")
	}
	if c.names("prompts/list", "prompts")["lugo_fivem_autopilot"] {
		t.Fatal("the autopilot prompt is listed without live control")
	}
}

func TestInvalidLiveConfigurationKeepsStaticTools(t *testing.T) {
	c := startLive(t, writeLiveConfig(t, `{"environment":"production"}`))
	tools := c.names("tools/list", "tools")
	if !tools["lugo_workspace"] || !tools["lugo_live_status"] || tools["lugo_live_stop"] {
		t.Fatalf("tools = %v", tools)
	}
	result := c.call("lugo_live_status", map[string]any{})
	structured, _ := result["structuredContent"].(map[string]any)
	if result["isError"] != true || structured["code"] != "not_configured" || !strings.Contains(structured["message"].(string), "development") {
		t.Fatalf("status = %v", result)
	}
	if c.call("lugo_workspace", map[string]any{})["isError"] == true {
		t.Fatal("a static tool failed")
	}
}

func TestLiveActionRoundTripAndStopDuringAnAction(t *testing.T) {
	var requests atomic.Int32
	address := fakeCompanion(t, &requests)
	data, _ := json.Marshal(map[string]any{
		"environment": "development",
		"server":      map[string]any{"address": address},
		"companion":   map[string]any{"token": map[string]any{"env": "LUGO_E2E_COMPANION_TOKEN"}},
		"clients":     []any{map[string]any{"name": "me", "identifier": "license:e2e"}},
		"dataDir":     t.TempDir(),
	})
	c := startLive(t, writeLiveConfig(t, string(data)))
	tools := c.names("tools/list", "tools")
	for _, want := range []string{"lugo_workspace", "lugo_live_status", "lugo_live_stop", "lugo_live_timeline", "lugo_wait_entry"} {
		if !tools[want] {
			t.Errorf("tool %s is not listed", want)
		}
	}
	if !c.names("prompts/list", "prompts")["lugo_fivem_autopilot"] {
		t.Error("the autopilot prompt is not listed")
	}

	status := c.call("lugo_live_status", map[string]any{})
	structured, _ := status["structuredContent"].(map[string]any)
	if status["isError"] == true || structured == nil || structured["usage"] == nil {
		t.Fatalf("status = %v", status)
	}
	if strings.Contains(string(mustJSON(status)), "license:e2e") {
		t.Fatal("the status leaked a client identifier")
	}
	if requests.Load() == 0 {
		t.Error("the status never reached the companion")
	}

	// A long action must neither block static tools nor the stop.
	started := time.Now()
	waiting := c.startCall("lugo_wait_entry", map[string]any{"name": "never-happens", "timeoutSec": 30})
	time.Sleep(300 * time.Millisecond)
	if c.call("lugo_workspace", map[string]any{})["isError"] == true {
		t.Fatal("a static tool failed during a live action")
	}
	if stopped := c.call("lugo_live_stop", map[string]any{"reason": "e2e"}); stopped["isError"] == true {
		t.Fatalf("stop = %v", stopped)
	}
	ended := waiting(10 * time.Second)
	if time.Since(started) > 10*time.Second {
		t.Fatal("the running action outlived the stop")
	}
	result, _ := ended["result"].(map[string]any)
	failure, _ := result["structuredContent"].(map[string]any)
	if result["isError"] != true || failure["code"] != "stopped" {
		t.Fatalf("the running action ended with %v", ended)
	}
	if again := c.call("lugo_wait_entry", map[string]any{"name": "x", "timeoutSec": 1}); again["isError"] != true {
		t.Fatalf("an action ran after the stop: %v", again)
	}
	timeline := c.call("lugo_live_timeline", map[string]any{"kind": "interrupt"})
	if !strings.Contains(string(mustJSON(timeline)), "e2e") {
		t.Fatalf("the stop is missing from the timeline: %v", timeline)
	}
}
