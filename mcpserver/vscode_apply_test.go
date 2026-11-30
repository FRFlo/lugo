package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestApplyWorkspaceEditWaitsForVSCodeAcknowledgement(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	syncDir := t.TempDir()
	if err := os.Chmod(syncDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_SYNC_DIR", syncDir)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	seen := make(chan vscodeApplyRequest, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer 01234567890123456789012345678901" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var request vscodeApplyRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "bad request", 400)
			return
		}
		seen <- request
		_ = json.NewEncoder(w).Encode(vscodeApplyResponse{OperationID: request.OperationID, State: "applied", Applied: true, Version: request.Version + 1, SourceHash: sourceHash([]byte(request.Text))})
	})}
	go server.Serve(listener)
	defer server.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	endpoint, _ := json.Marshal(vscodeApplyEndpoint{Root: root, Host: "127.0.0.1", Port: port, Token: "01234567890123456789012345678901"})
	endpointPath := filepath.Join(syncDir, "apply-endpoint.json")
	if err := os.WriteFile(endpointPath, endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_APPLY_ENDPOINT", endpointPath)
	snapshot, _ := json.Marshal(vscodeSnapshot{Format: vscodeSnapshotFormat, Root: root, Revision: 1, Files: map[string]vscodeSnapshotDoc{"main.lua": {Version: 7, Text: "return 1\n"}}})
	if err := os.WriteFile(filepath.Join(syncDir, "snapshot.json"), snapshot, 0600); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"edits": []any{map[string]any{"path": "main.lua", "sourceHash": sourceHash([]byte("return 1\n")), "version": 7, "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 7}, "end": map[string]int{"line": 0, "character": 8}}, "newText": "9"}}}}}
	result, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_apply_workspace_edit", Arguments: args})
	if err != nil || result.IsError {
		t.Fatalf("apply failed: %+v (%v)", result, err)
	}
	request := <-seen
	if request.OperationID == "" || request.Path != "main.lua" || request.Version != 7 || request.SourceHash != sourceHash([]byte("return 1\n")) || request.Text != "return 9\n" {
		t.Fatalf("editor request = %+v", request)
	}
	disk, _ := os.ReadFile(filepath.Join(root, "main.lua"))
	if string(disk) != "return 1\n" {
		t.Fatalf("editor buffer edit changed saved file: %q", disk)
	}
}

func TestUntitledSnapshotSyncsAndAppliesToVSCodeBuffer(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("return 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	workspace, err := newTestWorkspace(root)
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
	t.Setenv("LUGO_MCP_SYNC_DIR", dir)
	uri := "untitled:Untitled-9"
	source := "local editorName = 1\nreturn editorName\n"
	snapshot, _ := json.Marshal(vscodeSnapshot{Format: vscodeSnapshotFormat, Root: root, Revision: 1, Files: map[string]vscodeSnapshotDoc{}, Untitled: map[string]vscodeSnapshotDoc{uri: {Version: 7, Text: source}}})
	if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), snapshot, 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	seen := make(chan vscodeApplyRequest, 1)
	httpServer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request vscodeApplyRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "bad request", 400)
			return
		}
		seen <- request
		_ = json.NewEncoder(w).Encode(vscodeApplyResponse{OperationID: request.OperationID, State: "applied", Applied: true, Version: request.Version + 1, SourceHash: sourceHash([]byte(request.Text))})
	})}
	go httpServer.Serve(listener)
	defer httpServer.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	endpoint, _ := json.Marshal(vscodeApplyEndpoint{Root: root, Host: "127.0.0.1", Port: port, Token: "01234567890123456789012345678901"})
	endpointPath := filepath.Join(dir, "apply-endpoint.json")
	if err := os.WriteFile(endpointPath, endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_APPLY_ENDPOINT", endpointPath)
	if err := s.importVSCodeSnapshot(context.Background()); err != nil {
		t.Fatalf("import untitled VS Code buffer: %v", err)
	}
	if doc := workspace.Documents[uri]; doc == nil || !strings.Contains(string(doc.Source()), "editorName") {
		t.Fatalf("untitled VS Code buffer not indexed: %+v", doc)
	}
	args := map[string]any{"edits": []any{map[string]any{"path": uri, "sourceHash": sourceHash([]byte(source)), "version": 7, "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 6}, "end": map[string]int{"line": 0, "character": 16}}, "newText": "changedName"}}}}}
	result, err := s.applyWorkspaceEdit(context.Background(), highLevelRequest(t, args))
	if err != nil || result.IsError {
		t.Fatalf("untitled editor apply failed: %+v (%v)", result, err)
	}
	request := <-seen
	if request.Path != uri || request.Version != 7 || request.SourceHash != sourceHash([]byte(source)) || !strings.Contains(request.Text, "changedName") {
		t.Fatalf("VS Code apply request = %+v", request)
	}
}

func TestUntitledSnapshotUsesFirstRootAsItsMultiRootOwner(t *testing.T) {
	rootA, rootB := t.TempDir(), t.TempDir()
	for _, root := range []string{rootA, rootB} {
		if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("return 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dirA, dirB := t.TempDir(), t.TempDir()
	for _, dir := range []string{dirA, dirB} {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	uri := "untitled:Untitled-MultiRoot"
	snapshotA, _ := json.Marshal(vscodeSnapshot{Format: vscodeSnapshotFormat, Root: rootA, Revision: 1, Files: map[string]vscodeSnapshotDoc{}, Untitled: map[string]vscodeSnapshotDoc{uri: {Version: 1, Text: "return 42\n"}}})
	snapshotB, _ := json.Marshal(vscodeSnapshot{Format: vscodeSnapshotFormat, Root: rootB, Revision: 1, Files: map[string]vscodeSnapshotDoc{}, Untitled: map[string]vscodeSnapshotDoc{}})
	for file, data := range map[string][]byte{filepath.Join(dirA, "snapshot.json"): snapshotA, filepath.Join(dirB, "snapshot.json"): snapshotB} {
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	dirs, _ := json.Marshal(map[string]string{rootA: dirA, rootB: dirB})
	t.Setenv("LUGO_MCP_SYNC_DIR", dirA)
	t.Setenv("LUGO_MCP_SYNC_DIRS", string(dirs))
	t.Setenv("LUGO_MCP_UNTITLED_ROOT", rootA)
	for _, tc := range []struct {
		root    string
		wantDoc bool
	}{{rootA, true}, {rootB, false}} {
		workspace, err := newTestWorkspace(tc.root)
		if err != nil {
			t.Fatal(err)
		}
		if err := workspace.MCPSetWorkspaceFolders([]string{rootA, rootB}); err != nil {
			t.Fatal(err)
		}
		server, err := newServer(workspace, tc.root)
		if err != nil {
			t.Fatal(err)
		}
		if err := server.importVSCodeSnapshot(context.Background()); err != nil {
			t.Fatalf("root %s import: %v", tc.root, err)
		}
		_, found := workspace.Documents[uri]
		if found != tc.wantDoc {
			t.Fatalf("root %s owns untitled buffer = %v, want %v", tc.root, found, tc.wantDoc)
		}
	}
}
