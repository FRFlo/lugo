package mcpserver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestASTSnapshotConcurrentUpdates(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("local value = 1\nreturn value\n"), 0600); err != nil {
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
	impl := mcp.NewServer(&mcp.Implementation{Name: "race-parity", Version: "1"}, nil)
	s.registerASTTools(impl)
	s.registerDocumentTools(impl)
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "race-client", Version: "1"}, nil)
	session, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 1; i <= 100; i++ {
			_, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "lugo_open_document", Arguments: map[string]any{"path": "main.lua", "text": fmt.Sprintf("local value = %d\nreturn value\n", i), "version": i}})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "lugo_ast_inspect", Arguments: map[string]any{"path": "main.lua", "line": 0, "character": 14}})
		}
	}()
	wg.Wait()
}
