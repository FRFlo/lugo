package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/FRFlo/lugo/lsp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerWorkspaceFixTools exposes source.fixAll across indexed workspace
// documents as a read-only WorkspaceEdit.
func (s *server) registerWorkspaceFixTools(m *mcp.Server) {
	s.tool(m, &mcp.Tool{
		Name:         "lugo_workspace_safe_fixes",
		Description:  "Return safe source.fixAll edits for Lua files in the workspace without modifying files.",
		InputSchema:  schema(`{"type":"object"}`),
		OutputSchema: schema(`{"type":"object","required":["changes"],"properties":{"changes":{"type":"object"}}}`),
	}, s.workspaceSafeFixes)
}

func (s *server) workspaceSafeFixes(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	summary, err := s.summary()
	if err != nil {
		return nil, err
	}
	documents := summary["documents"].([]string)
	edit := lsp.WorkspaceEdit{Changes: make(map[string][]lsp.TextEdit)}
	for _, uri := range documents {
		parsed, err := url.Parse(uri)
		if err != nil {
			return nil, fmt.Errorf("invalid indexed document URI: %s", uri)
		}
		if parsed.Scheme != "file" {
			continue
		}
		if err := s.validateAdvancedURI(uri); err != nil {
			return nil, err
		}
		path := filepath.FromSlash(parsed.Path)
		if len(path) >= 3 && path[0] == filepath.Separator && path[2] == ':' {
			path = path[1:]
		}
		if filepath.Ext(path) != ".lua" {
			continue
		}
		rel, err := filepath.Rel(s.root, path)
		if err != nil {
			return nil, fmt.Errorf("resolve indexed document path: %w", err)
		}
		if _, err := s.safePath(rel); err != nil {
			return nil, fmt.Errorf("indexed document escapes workspace root: %s", uri)
		}

		params, err := json.Marshal(map[string]any{
			"textDocument": map[string]string{"uri": uri},
			"range":        lsp.Range{},
			"context":      lsp.CodeActionContext{Only: []string{"source.fixAll"}},
		})
		if err != nil {
			return nil, err
		}
		result, err := s.request(ctx, "textDocument/codeAction", params)
		if err != nil {
			return nil, err
		}
		var actions []lsp.CodeAction
		if err := json.Unmarshal(result, &actions); err != nil {
			return nil, fmt.Errorf("decode safe fixes for %s: %w", uri, err)
		}
		for _, action := range actions {
			if action.Kind != "source.fixAll" || action.Edit == nil {
				continue
			}
			for changedURI, edits := range action.Edit.Changes {
				if err := s.validateAdvancedURI(changedURI); err != nil {
					return nil, err
				}
				edit.Changes[changedURI] = append(edit.Changes[changedURI], edits...)
			}
		}
	}
	data, err := json.Marshal(edit)
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}
