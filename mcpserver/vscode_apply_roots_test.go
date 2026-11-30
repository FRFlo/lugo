package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestVSCodeBatchRoutesEachDeclaredRoot(t *testing.T) {
	base := t.TempDir()
	primary, other := filepath.Join(base, "primary"), filepath.Join(base, "other")
	for _, root := range []string{primary, other} {
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []struct{ root, name, text string }{{primary, "same.lua", "return 1\n"}, {other, "same.lua", "return 2\n"}} {
		if err := os.WriteFile(filepath.Join(file.root, file.name), []byte(file.text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	workspace, err := newTestWorkspace(primary)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, primary)
	if err != nil {
		t.Fatal(err)
	}
	endpoints := map[string]string{}
	seen := make(chan string, 2)
	for _, root := range []string{primary, other} {
		dir := filepath.Join(base, "endpoint-"+filepath.Base(root))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		go http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var raw map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
				http.Error(w, "bad request", 400)
				return
			}
			var request vscodeApplyBatchRequest
			_ = json.Unmarshal(raw["operationId"], &request.OperationID)
			var files []vscodeApplyFile
			if raw["files"] != nil {
				_ = json.Unmarshal(raw["files"], &files)
			} else {
				var single vscodeApplyRequest
				_ = json.Unmarshal(mustJSON(raw), &single)
				request.OperationID = single.OperationID
				files = []vscodeApplyFile{{Path: single.Path, Version: single.Version, SourceHash: single.SourceHash, Text: single.Text}}
			}
			if len(files) != 1 {
				http.Error(w, "expected root batch", 400)
				return
			}
			seen <- filepath.Base(root) + ":" + files[0].Path
			file := files[0]
			_ = json.NewEncoder(w).Encode(vscodeApplyResponse{OperationID: request.OperationID, State: "applied", Applied: true, Version: file.Version + 1, SourceHash: sourceHash([]byte(file.Text))})
		}))
		endpointPath := filepath.Join(dir, "endpoint.json")
		data, _ := json.Marshal(vscodeApplyEndpoint{Root: root, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Token: "01234567890123456789012345678901"})
		if err := os.WriteFile(endpointPath, data, 0600); err != nil {
			t.Fatal(err)
		}
		endpoints[root] = endpointPath
	}
	mapping, _ := json.Marshal(endpoints)
	t.Setenv("LUGO_MCP_APPLY_ENDPOINTS", string(mapping))
	result, err := s.applyToVSCodeBatchWithRoots(context.Background(), []vscodeApplyFile{
		{Path: "same.lua", Version: 1, SourceHash: sourceHash([]byte("return 1\n")), Text: "return 3\n"},
		{Path: "@other/same.lua", Version: 1, SourceHash: sourceHash([]byte("return 2\n")), Text: "return 4\n"},
	}, []string{primary, other})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied || len(result.Operations) != 2 || len(result.Files) != 2 {
		t.Fatalf("result = %+v", result)
	}
	for _, operation := range result.Operations {
		if len(operation.Files) != 1 || operation.Files[0].Path != "same.lua" {
			t.Fatalf("operation missing file result: %+v", operation)
		}
	}
	got := map[string]bool{<-seen: true, <-seen: true}
	if !got["primary:same.lua"] || !got["other:same.lua"] {
		t.Fatalf("routed requests = %v", got)
	}
}

func mustJSON(value any) []byte { data, _ := json.Marshal(value); return data }

func TestVSCodeBatchValidatesEveryEndpointBeforeWriting(t *testing.T) {
	base := t.TempDir()
	primary, other := filepath.Join(base, "primary"), filepath.Join(base, "other")
	for _, root := range []string{primary, other} {
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "same.lua"), []byte("return 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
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
	calls := make(chan struct{}, 1)
	go http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls <- struct{}{}; http.Error(w, "unexpected", 500) }))
	endpointPath := filepath.Join(dir, "endpoint.json")
	data, _ := json.Marshal(vscodeApplyEndpoint{Root: primary, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Token: "01234567890123456789012345678901"})
	if err := os.WriteFile(endpointPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	mapping, _ := json.Marshal(map[string]string{primary: endpointPath})
	t.Setenv("LUGO_MCP_APPLY_ENDPOINTS", string(mapping))
	_, err = s.applyToVSCodeBatchWithRoots(context.Background(), []vscodeApplyFile{{Path: "same.lua", Version: 1, Text: "return 3\n"}, {Path: "@other/same.lua", Version: 1, Text: "return 4\n"}}, []string{primary, other})
	if err == nil {
		t.Fatal("expected missing secondary bridge error")
	}
	select {
	case <-calls:
		t.Fatal("primary bridge received a write before endpoint prevalidation completed")
	default:
	}
}
