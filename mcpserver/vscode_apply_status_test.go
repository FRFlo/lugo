package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FRFlo/lugo/lsp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestVSCodeApplyStatusReconcilesAppliedOperation(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("return 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	workspace, err := lsp.NewMCPWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, root)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	token, id, text := "01234567890123456789012345678901", "0123456789abcdef0123456789abcdef", "return 2\n"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Path != "/status/"+id {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(vscodeApplyResponse{OperationID: id, State: "applied", Applied: true, Version: 3, SourceHash: sourceHash([]byte(text)), Path: "main.lua", Text: text})
	})}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	endpoint, _ := json.Marshal(vscodeApplyEndpoint{Root: root, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Token: token})
	endpointPath := filepath.Join(dir, "apply-endpoint.json")
	if err := os.WriteFile(endpointPath, endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_APPLY_ENDPOINT", endpointPath)

	impl := mcp.NewServer(&mcp.Implementation{Name: "status-test", Version: "1"}, nil)
	s.registerStatusTools(impl)
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(context.Background(), a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "status-client", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for range 2 { // Reconciliation is safe to retry.
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_vscode_apply_status", Arguments: map[string]any{"operationId": id}})
		if err != nil || result.IsError {
			t.Fatalf("status call: result=%+v err=%v", result, err)
		}
		if got := result.StructuredContent.(map[string]any)["reconciled"]; got != true {
			t.Fatalf("reconciled = %v, want true", got)
		}
	}
	state := s.snapshotState()
	if got := state.files["main.lua"]; got.version != 3 || got.text != text {
		t.Fatalf("snapshot state = %+v", got)
	}
	indexed := workspace.Documents[workspace.MCPDocumentURI(filepath.Join(root, "main.lua"))]
	if indexed == nil || string(indexed.Source()) != text {
		t.Fatalf("indexed text = %q, want %q", indexed.Source(), text)
	}
}

func TestApplyVSCodeKeepsOperationIDWhenResponseIsLost(t *testing.T) {
	_, root := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/apply" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Error("HTTP server does not support hijacking")
			return
		}
		conn, _, err := hijacker.Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	}))
	defer bridge.Close()
	address := bridge.Listener.Addr().(*net.TCPAddr)
	token := "01234567890123456789012345678901"
	endpoint, _ := json.Marshal(vscodeApplyEndpoint{Root: root, Host: "127.0.0.1", Port: address.Port, Token: token})
	endpointPath := filepath.Join(dir, "apply-endpoint.json")
	if err := os.WriteFile(endpointPath, endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_APPLY_ENDPOINT", endpointPath)
	s := &server{root: root}
	result, err := s.applyToVSCode(context.Background(), "main.lua", sourceHash([]byte("return 1\n")), 1, "return 2\n")
	if err == nil || result.State != "indeterminate" || !vscodeOperationIDPattern.MatchString(result.OperationID) {
		t.Fatalf("result=%+v err=%v; want retained indeterminate operation ID", result, err)
	}
	if !strings.Contains(err.Error(), result.OperationID) {
		t.Fatalf("error %q does not include operation ID %q", err, result.OperationID)
	}
}

func TestVSCodeApplyStatusRejectsMalformedOperationIDs(t *testing.T) {
	s := &server{}
	_, err := s.vscodeApplyOperationStatus(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(`{"operationId":"../status"}`)}})
	if err == nil {
		t.Fatal("malformed operation ID was accepted")
	}
}
