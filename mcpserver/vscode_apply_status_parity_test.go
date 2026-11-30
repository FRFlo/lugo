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

func TestParityVSCodeApplyOperationStatus(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	token := "01234567890123456789012345678901"
	id := "0123456789abcdef0123456789abcdef"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Path != "/status/"+id {
			http.Error(w, "invalid request", 400)
			return
		}
		_, _ = w.Write([]byte(`{"state":"applied","applied":true,"operationId":"` + id + `"}`))
	})}
	go server.Serve(listener)
	defer server.Close()
	endpoint, _ := json.Marshal(vscodeApplyEndpoint{Root: root, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Token: token})
	endpointPath := filepath.Join(dir, "apply-endpoint.json")
	if err := os.WriteFile(endpointPath, endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_APPLY_ENDPOINT", endpointPath)
	got := parityCall(t, s, "lugo_vscode_apply_status", map[string]any{"operationId": id})
	if !strings.Contains(got, `"applied"`) {
		t.Fatalf("status: %s", got)
	}
}

func TestParityVSCodeMultiBufferEdit(t *testing.T) {
	s, root := paritySession(t, map[string]string{"a.lua": "return 1\n", "b.lua": "return 2\n"})
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_SYNC_DIR", dir)
	token := "01234567890123456789012345678901"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			OperationID string `json:"operationId"`
			Files       []struct {
				Path    string `json:"path"`
				Text    string `json:"text"`
				Version int    `json:"version"`
			} `json:"files"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Files) != 2 {
			http.Error(w, "expected batch", 400)
			return
		}
		results := make([]map[string]any, 0, 2)
		for _, file := range request.Files {
			results = append(results, map[string]any{"path": file.Path, "version": file.Version + 1, "sourceHash": sourceHash([]byte(file.Text))})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"operationId": request.OperationID, "state": "applied", "applied": true, "files": results})
	})}
	go server.Serve(listener)
	defer server.Close()
	endpoint, _ := json.Marshal(vscodeApplyEndpoint{Root: root, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Token: token})
	endpointPath := filepath.Join(dir, "apply-endpoint.json")
	if err := os.WriteFile(endpointPath, endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_APPLY_ENDPOINT", endpointPath)
	snapshot, _ := json.Marshal(vscodeSnapshot{Format: vscodeSnapshotFormat, Root: root, Revision: 1, Files: map[string]vscodeSnapshotDoc{"a.lua": {Version: 1, Text: "return 1\n"}, "b.lua": {Version: 1, Text: "return 2\n"}}})
	if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), snapshot, 0600); err != nil {
		t.Fatal(err)
	}
	edits := []any{}
	for _, f := range []struct{ path, old, new string }{{"a.lua", "1", "3"}, {"b.lua", "2", "4"}} {
		edits = append(edits, map[string]any{"path": f.path, "sourceHash": sourceHash([]byte("return " + f.old + "\n")), "version": 1, "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 7}, "end": map[string]int{"line": 0, "character": 8}}, "newText": f.new}}})
	}
	parityCall(t, s, "lugo_apply_workspace_edit", map[string]any{"edits": edits})
}

func TestParityApplyVSCodeSecondaryRootBuffer(t *testing.T) {
	base := t.TempDir()
	primary := filepath.Join(base, "primary")
	other := filepath.Join(base, "other")
	for _, dir := range []string{primary, other} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte("return 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dirs := map[string]string{}
	for _, root := range []string{primary, other} {
		dir := filepath.Join(base, "sync-"+filepath.Base(root))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		dirs[root] = dir
		snapshot, _ := json.Marshal(vscodeSnapshot{Format: vscodeSnapshotFormat, Root: root, Revision: 1, Files: map[string]vscodeSnapshotDoc{"main.lua": {Version: 1, Text: "return 2\n"}}})
		if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), snapshot, 0600); err != nil {
			t.Fatal(err)
		}
	}
	folders, _ := json.Marshal([]string{primary, other})
	t.Setenv("LUGO_MCP_WORKSPACE_FOLDERS", string(folders))
	dirsJSON, _ := json.Marshal(dirs)
	t.Setenv("LUGO_MCP_SYNC_DIRS", string(dirsJSON))
	t.Setenv("LUGO_MCP_SYNC_DIR", dirs[primary])
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	seen := make(chan string, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req vscodeApplyRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid", 400)
			return
		}
		seen <- req.Path
		_ = json.NewEncoder(w).Encode(vscodeApplyResponse{OperationID: req.OperationID, State: "applied", Applied: true, Version: req.Version + 1, SourceHash: sourceHash([]byte(req.Text))})
	})}
	go server.Serve(listener)
	defer server.Close()
	endpoint, _ := json.Marshal(vscodeApplyEndpoint{Root: other, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Token: "01234567890123456789012345678901"})
	endpointPath := filepath.Join(dirs[other], "apply-endpoint.json")
	if err := os.WriteFile(endpointPath, endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	endpoints, _ := json.Marshal(map[string]string{other: endpointPath})
	t.Setenv("LUGO_MCP_APPLY_ENDPOINTS", string(endpoints))
	workspace, err := NewWorkspaceWithInitialOptions(primary, "{}")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, primary)
	if err != nil {
		t.Fatal(err)
	}
	impl := mcp.NewServer(&mcp.Implementation{Name: "multi-editor", Version: "1"}, nil)
	s.registerTools(impl)
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	session, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	parityCall(t, session, "lugo_apply_workspace_edit", map[string]any{"edits": []any{map[string]any{"path": "@other/main.lua", "sourceHash": sourceHash([]byte("return 2\n")), "version": 1, "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 7}, "end": map[string]int{"line": 0, "character": 8}}, "newText": "3"}}}}})
	if got := <-seen; got != "main.lua" {
		t.Fatalf("editor path = %q", got)
	}
}

func TestParityVSCodeBatchDoesNotRouteSecondaryFileToPrimaryEndpoint(t *testing.T) {
	base := t.TempDir()
	primary := filepath.Join(base, "primary")
	other := filepath.Join(base, "other")
	for _, dir := range []string{primary, other} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(primary, "a.lua"), []byte("return 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "b.lua"), []byte("return 2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	workspace, err := newTestWorkspace(primary)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, primary)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "endpoint")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	misrouted := make(chan bool, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request vscodeApplyBatchRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		bad := false
		for _, file := range request.Files {
			if file.Path == "b.lua" {
				bad = true
			}
		}
		misrouted <- bad
		http.Error(w, "rejected", 409)
	})}
	go server.Serve(listener)
	defer server.Close()
	endpoint, _ := json.Marshal(vscodeApplyEndpoint{Root: primary, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Token: "01234567890123456789012345678901"})
	endpointPath := filepath.Join(dir, "apply-endpoint.json")
	if err := os.WriteFile(endpointPath, endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_APPLY_ENDPOINT", endpointPath)
	_, _ = s.applyToVSCodeBatchWithRoots(context.Background(), []vscodeApplyFile{{Path: "a.lua", Version: 1, SourceHash: sourceHash([]byte("return 1\n")), Text: "return 3\n"}, {Path: "@other/b.lua", Version: 1, SourceHash: sourceHash([]byte("return 2\n")), Text: "return 4\n"}}, []string{primary, other})
	select {
	case bad := <-misrouted:
		if bad {
			t.Fatal("secondary root edit sent to primary editor endpoint")
		}
	default:
	}
}

func TestParityVSCodeApplyStatusSecondaryRoot(t *testing.T) {
	base := t.TempDir()
	primary := filepath.Join(base, "primary")
	other := filepath.Join(base, "other")
	for _, p := range []string{primary, other} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	folders, _ := json.Marshal([]string{primary, other})
	t.Setenv("LUGO_MCP_WORKSPACE_FOLDERS", string(folders))
	workspace, err := NewWorkspaceWithInitialOptions(primary, "{}")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, primary)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "endpoint")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	id := "0123456789abcdef0123456789abcdef"
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status/"+id {
			http.Error(w, "bad path", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"operationId": id, "state": "pending"})
	})}
	go server.Serve(listener)
	defer server.Close()
	endpoint, _ := json.Marshal(vscodeApplyEndpoint{Root: other, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Token: "01234567890123456789012345678901"})
	endpointPath := filepath.Join(dir, "apply-endpoint.json")
	if err := os.WriteFile(endpointPath, endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	endpoints, _ := json.Marshal(map[string]string{other: endpointPath})
	t.Setenv("LUGO_MCP_APPLY_ENDPOINTS", string(endpoints))
	impl := mcp.NewServer(&mcp.Implementation{Name: "status-secondary", Version: "1"}, nil)
	s.registerTools(impl)
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	session, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	got := parityCall(t, session, "lugo_vscode_apply_status", map[string]any{"operationId": id, "root": "@other"})
	if !strings.Contains(got, "pending") {
		t.Fatalf("secondary operation status: %s", got)
	}
}

func TestParityReconcileAppliedVSCodeSecondaryRoot(t *testing.T) {
	base := t.TempDir()
	primary := filepath.Join(base, "primary")
	other := filepath.Join(base, "other")
	for _, root := range []string{primary, other} {
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("local saved = 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dirs := map[string]string{}
	for _, root := range []string{primary, other} {
		dir := filepath.Join(base, "sync-"+filepath.Base(root))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		dirs[root] = dir
		snapshot, _ := json.Marshal(vscodeSnapshot{Format: vscodeSnapshotFormat, Root: root, Revision: 1, Files: map[string]vscodeSnapshotDoc{"main.lua": {Version: 1, Text: "local oldName = 1\n"}}})
		if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), snapshot, 0600); err != nil {
			t.Fatal(err)
		}
	}
	folders, _ := json.Marshal([]string{primary, other})
	t.Setenv("LUGO_MCP_WORKSPACE_FOLDERS", string(folders))
	dirsJSON, _ := json.Marshal(dirs)
	t.Setenv("LUGO_MCP_SYNC_DIRS", string(dirsJSON))
	t.Setenv("LUGO_MCP_SYNC_DIR", dirs[primary])
	id := "0123456789abcdef0123456789abcdef"
	text := "local resolvedName = 2\n"
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(vscodeApplyResponse{OperationID: id, State: "applied", Applied: true, Path: "main.lua", Text: text, Version: 2, SourceHash: sourceHash([]byte(text))})
	})}
	go server.Serve(listener)
	defer server.Close()
	endpoint, _ := json.Marshal(vscodeApplyEndpoint{Root: other, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Token: "01234567890123456789012345678901"})
	path := filepath.Join(dirs[other], "apply-endpoint.json")
	if err := os.WriteFile(path, endpoint, 0600); err != nil {
		t.Fatal(err)
	}
	endpoints, _ := json.Marshal(map[string]string{other: path})
	t.Setenv("LUGO_MCP_APPLY_ENDPOINTS", string(endpoints))
	workspace, err := NewWorkspaceWithInitialOptions(primary, "{}")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, primary)
	if err != nil {
		t.Fatal(err)
	}
	impl := mcp.NewServer(&mcp.Implementation{Name: "reconcile-secondary", Version: "1"}, nil)
	s.registerTools(impl)
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	session, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	got := parityCall(t, session, "lugo_vscode_apply_status", map[string]any{"operationId": id, "root": "@other"})
	if !strings.Contains(got, `"reconciled": true`) && !strings.Contains(got, `"reconciled":true`) {
		t.Fatalf("not reconciled: %s", got)
	}
	symbols := parityCall(t, session, "lugo_document_symbols", map[string]any{"path": "@other/main.lua"})
	if !strings.Contains(symbols, "resolvedName") {
		t.Fatalf("reconciled content missing: %s", symbols)
	}
}
