package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestUntitledDocumentUsesItsURIWithoutCreatingAFile(t *testing.T) {
	session, root := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	uri := "untitled:Untitled-42"
	source := "local temporaryName = 1\nreturn temporaryName\n"
	parityCall(t, session, "lugo_open_document", map[string]any{"path": uri, "text": source, "version": 4})
	if got := parityCall(t, session, "lugo_document_symbols", map[string]any{"path": uri}); !strings.Contains(got, "temporaryName") {
		t.Fatalf("untitled document was not analyzed: %s", got)
	}
	inspected := parityCall(t, session, "lugo_ast_inspect", map[string]any{"path": uri, "line": 0, "character": 12})
	var snapshot struct {
		SourceHash    string `json:"sourceHash"`
		SourceVersion int    `json:"sourceVersion"`
	}
	if err := json.Unmarshal([]byte(inspected), &snapshot); err != nil || snapshot.SourceHash != sourceHash([]byte(source)) || snapshot.SourceVersion != 4 {
		t.Fatalf("untitled hash/version: %s (%v)", inspected, err)
	}
	if _, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_open_document", Arguments: map[string]any{"path": uri, "text": source, "version": 4}}); err == nil {
		t.Fatal("accepted a duplicate untitled document version")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".lugo-untitled-") {
			t.Fatalf("untitled document touched workspace files: %v (%v)", entries, err)
		}
	}
	parityCall(t, session, "lugo_close_document", map[string]any{"path": uri})
	if _, err := os.Stat(filepath.Join(root, ".lugo-untitled")); !os.IsNotExist(err) {
		t.Fatalf("unexpected untitled backing path: %v", err)
	}
}
