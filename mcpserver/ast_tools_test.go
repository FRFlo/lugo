package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func astToolSession(t *testing.T, source string) (*mcp.ClientSession, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte(source), 0600); err != nil {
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
	impl := mcp.NewServer(&mcp.Implementation{Name: "ast-test", Version: "1"}, nil)
	s.registerASTTools(impl)
	a, b := mcp.NewInMemoryTransports()
	if _, err = impl.Connect(context.Background(), a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "ast-client", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, root
}

func TestASTEditRejectsInvalidSyntaxAndOverlappingOperations(t *testing.T) {
	s, _ := astToolSession(t, "return 1\n")
	inspected := callASTTool(t, s, "lugo_ast_inspect", map[string]any{"path": "main.lua", "line": 0, "character": 7})
	var snapshot struct {
		SourceHash string `json:"sourceHash"`
		Node       struct {
			ID uint32 `json:"id"`
		} `json:"node"`
	}
	if err := json.Unmarshal([]byte(inspected), &snapshot); err != nil {
		t.Fatal(err)
	}
	for name, operations := range map[string][]any{
		"invalid syntax": {map[string]any{"nodeId": snapshot.Node.ID, "operation": "replace", "text": "("}},
		"overlap":        {map[string]any{"nodeId": snapshot.Node.ID, "operation": "replace", "text": "2"}, map[string]any{"nodeId": snapshot.Node.ID, "operation": "delete"}},
	} {
		_, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_ast_edit", Arguments: map[string]any{"path": "main.lua", "sourceHash": snapshot.SourceHash, "operations": operations}})
		if err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}

func callASTTool(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	result, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError || len(result.Content) == 0 {
		t.Fatalf("%s: %+v", name, result)
	}
	content, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("unexpected content %T", result.Content[0])
	}
	return content.Text
}
