package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tests must not depend on, nor start, the live control of the developer.
func init() {
	if os.Getenv(live.ConfigEnv) == "" {
		os.Setenv(live.ConfigEnv, live.ConfigOff)
	}
}

func connectSetup(t *testing.T, root string, options *mcp.ClientOptions) (*server, *mcp.ClientSession) {
	t.Helper()
	return connectSetupVersion(t, root, "", options)
}

func connectSetupVersion(t *testing.T, root, version string, options *mcp.ClientOptions) (*server, *mcp.ClientSession) {
	t.Helper()
	var serverOptions *mcp.ServerOptions
	if version != "" {
		serverOptions = &mcp.ServerOptions{SupportedProtocolVersions: []string{version}}
	}
	s := &server{root: root}
	m := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, serverOptions)
	s.registerLiveTools(m)
	t.Cleanup(s.stopLive)
	serverSide, clientSide := mcp.NewInMemoryTransports()
	if _, err := m.Connect(t.Context(), serverSide, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, options).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return s, session
}

func callSetup(t *testing.T, session *mcp.ClientSession, name string, args any) (map[string]any, bool) {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &out); err != nil {
		t.Fatal(err)
	}
	return out, result.IsError
}

func toolNames(t *testing.T, session *mcp.ClientSession) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	for tool, err := range session.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		names[tool.Name] = true
	}
	return names
}

func approvePage(t *testing.T, target string) {
	t.Helper()
	response, err := http.PostForm(target, url.Values{"choice": {"approve"}, "development": {"yes"}})
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
}

var setupArguments = map[string]any{"development": true, "provider": "none", "address": "127.0.0.1:1"}

func TestSetupEnablesLiveToolsWithoutRestart(t *testing.T) {
	t.Setenv(live.ConfigEnv, filepath.Join(t.TempDir(), "live.json"))
	changed := make(chan struct{}, 10)
	s, session := connectSetup(t, t.TempDir(), &mcp.ClientOptions{ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} }})
	if names := toolNames(t, session); !names["lugo_setup_apply"] || names["lugo_server_restart"] {
		t.Fatalf("before: %v", names)
	}
	out, _ := callSetup(t, session, "lugo_setup_apply", setupArguments)
	page, _ := out["url"].(string)
	if page == "" {
		t.Fatalf("no link for a client without elicitation: %v", out)
	}
	if out, _ := callSetup(t, session, "lugo_setup_status", map[string]any{"waitSec": 0}); out["state"] != "waiting_for_user" {
		t.Fatalf("%v", out)
	}
	approvePage(t, page)
	if out, _ := callSetup(t, session, "lugo_setup_status", nil); out["state"] != "done" {
		t.Fatalf("%v", out)
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("the client is not told that the tools changed")
	}
	if names := toolNames(t, session); !names["lugo_server_restart"] || !names["lugo_live_status"] {
		t.Fatalf("after: %v", names)
	}

	// Reconfiguring drops the hidden tools and keeps an emergency stop.
	callSetup(t, session, "lugo_live_stop", map[string]any{"reason": "user"})
	arguments := map[string]any{"development": true, "tools": []string{"player"}}
	out, _ = callSetup(t, session, "lugo_setup_apply", arguments)
	approvePage(t, out["url"].(string))
	if names := toolNames(t, session); names["lugo_server_restart"] || !names["lugo_player_teleport"] || !names["lugo_setup_apply"] {
		t.Fatalf("filtered: %v", names)
	}
	if usage := s.live.env.Registry.Usage(); usage.Stopped != "user" {
		t.Fatalf("the stop was lifted: %+v", usage)
	}
}

func TestSetupUsesTheClientToOpenThePage(t *testing.T) {
	// Before 2026-07-28 the server sends the request itself.
	for _, version := range []string{"", "2025-11-25"} {
		t.Run("protocol "+version, func(t *testing.T) { testSetupOpensPage(t, version) })
	}
}

func testSetupOpensPage(t *testing.T, version string) {
	t.Setenv(live.ConfigEnv, filepath.Join(t.TempDir(), "live.json"))
	answer := "accept"
	_, session := connectSetupVersion(t, t.TempDir(), version, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			if !strings.HasPrefix(req.Params.URL, "http://127.0.0.1:") {
				t.Errorf("url = %q", req.Params.URL)
			}
			return &mcp.ElicitResult{Action: answer}, nil
		},
	})
	out, failed := callSetup(t, session, "lugo_setup_apply", setupArguments)
	if _, shown := out["url"]; failed || shown {
		t.Fatalf("the agent gets the approval address: %v", out)
	}
	answer = "decline"
	if out, failed := callSetup(t, session, "lugo_setup_apply", setupArguments); !failed || out["code"] != live.CodeNotAllowed {
		t.Fatalf("%v", out)
	}
	if out, _ := callSetup(t, session, "lugo_setup_status", nil); out["state"] != "declined" {
		t.Fatalf("%v", out)
	}
}

func TestLiveControlStaysOffOutsideItsWorkspaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.json")
	allowed := t.TempDir()
	data, _ := json.Marshal(map[string]any{"environment": "development", "workspaces": []string{allowed}})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(live.ConfigEnv, path)
	_, session := connectSetup(t, allowed, nil)
	if !toolNames(t, session)["lugo_live_status"] {
		t.Error("live control is off in its own workspace")
	}
	_, session = connectSetup(t, t.TempDir(), nil)
	if names := toolNames(t, session); names["lugo_live_status"] || !names["lugo_setup_detect"] {
		t.Errorf("elsewhere: %v", names)
	}
}
