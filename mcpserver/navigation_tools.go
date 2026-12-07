package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"math"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerNavigationTools adds read-only LSP navigation and deferred-resolution
// tools. Call it from registerTools when assembling the public tool catalog.
func (s *server) registerNavigationTools(m *mcp.Server) {
	position := `{"type":"object","required":["path","line","character"],"properties":{"path":{"type":"string"},"line":{"type":"integer","minimum":0},"character":{"type":"integer","minimum":0}}}`
	rangeInput := `{"type":"object","required":["path","line","character","endLine","endCharacter"],"properties":{"path":{"type":"string"},"line":{"type":"integer","minimum":0},"character":{"type":"integer","minimum":0},"endLine":{"type":"integer","minimum":0},"endCharacter":{"type":"integer","minimum":0}}}`
	itemInput := `{"type":"object","required":["item"],"properties":{"item":{"type":"object"}}}`
	debugExportInput := `{"type":"object","properties":{"categories":{"type":"array","items":{"type":"string","enum":["tokens","identifiers","ast","semantic","globalIndex"]}}}}`
	for _, entry := range []struct {
		name, description string
		input             json.RawMessage
		handler           mcp.ToolHandler
	}{
		{"lugo_call_hierarchy_incoming", s.message("mcp.description.lugo_call_hierarchy_incoming"), schema(itemInput), s.callHierarchy("callHierarchy/incomingCalls")},
		{"lugo_call_hierarchy_outgoing", s.message("mcp.description.lugo_call_hierarchy_outgoing"), schema(itemInput), s.callHierarchy("callHierarchy/outgoingCalls")},
		{"lugo_completion_resolve", s.message("mcp.description.lugo_completion_resolve"), schema(itemInput), s.resolveNavigationItem("completionItem/resolve", "item")},
		{"lugo_code_lens_resolve", s.message("mcp.description.lugo_code_lens_resolve"), schema(itemInput), s.resolveNavigationItem("codeLens/resolve", "codeLens")},
		{"lugo_inlay_hint_resolve", s.message("mcp.description.lugo_inlay_hint_resolve"), schema(itemInput), s.resolveNavigationItem("inlayHint/resolve", "item")},
		{"lugo_document_link_resolve", s.message("mcp.description.lugo_document_link_resolve"), schema(itemInput), s.resolveNavigationItem("documentLink/resolve", "item")},
		{"lugo_debug_export", s.message("mcp.description.lugo_debug_export"), schema(debugExportInput), s.debugExport},
		{"lugo_document_highlights", s.message("mcp.description.lugo_document_highlights"), schema(position), s.navigationPosition("textDocument/documentHighlight")},
		{"lugo_linked_editing", s.message("mcp.description.lugo_linked_editing"), schema(position), s.navigationPosition("textDocument/linkedEditingRange")},
		{"lugo_semantic_tokens_range", s.message("mcp.description.lugo_semantic_tokens_range"), schema(rangeInput), s.navigationRange("textDocument/semanticTokens/range")},
	} {
		s.tool(m, &mcp.Tool{Name: entry.name, Description: entry.description, InputSchema: entry.input}, entry.handler)
	}
}

type navigationPositionArgs struct {
	Path         string `json:"path"`
	Line         int    `json:"line"`
	Character    int    `json:"character"`
	EndLine      int    `json:"endLine"`
	EndCharacter int    `json:"endCharacter"`
}

func (s *server) navigationPosition(method string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args navigationPositionArgs
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return nil, err
		}
		path, err := s.documentPath(args.Path)
		if err != nil {
			return nil, err
		}
		params := map[string]any{"textDocument": map[string]string{"uri": s.workspace.MCPDocumentURI(path)}, "position": map[string]int{"line": args.Line, "character": args.Character}}
		return s.navigationRequest(ctx, method, params)
	}
}

func (s *server) navigationRange(method string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args navigationPositionArgs
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return nil, err
		}
		path, err := s.documentPath(args.Path)
		if err != nil {
			return nil, err
		}
		params := map[string]any{"textDocument": map[string]string{"uri": s.workspace.MCPDocumentURI(path)}, "range": map[string]any{"start": map[string]int{"line": args.Line, "character": args.Character}, "end": map[string]int{"line": args.EndLine, "character": args.EndCharacter}}}
		return s.navigationRequest(ctx, method, params)
	}
}

func (s *server) callHierarchy(method string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			Item map[string]any `json:"item"`
		}
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return nil, err
		}
		if args.Item == nil {
			return nil, fmt.Errorf("%s", message("mcp.navigation.item_required"))
		}
		if err := validateCallHierarchyItem(args.Item); err != nil {
			return nil, err
		}
		params := map[string]any{"item": args.Item}
		if err := s.validateAdvancedParams(params); err != nil {
			return nil, err
		}
		return s.navigationRequest(ctx, method, params)
	}
}

func validateCallHierarchyItem(item map[string]any) error {
	data, ok := item["data"].(map[string]any)
	if !ok {
		return fmt.Errorf("%s", message("mcp.navigation.identity"))
	}
	defID, ok := data["defId"].(float64)
	if !ok || math.IsNaN(defID) || math.IsInf(defID, 0) || defID < 1 || defID > math.MaxUint32 || math.Trunc(defID) != defID {
		return fmt.Errorf("%s", message("mcp.navigation.def_id"))
	}
	if uri, ok := data["uri"].(string); !ok || uri == "" {
		return fmt.Errorf("%s", message("mcp.navigation.data_uri"))
	}
	if uri, ok := item["uri"].(string); !ok || uri == "" {
		return fmt.Errorf("%s", message("mcp.navigation.uri"))
	}
	return nil
}

func (s *server) resolveNavigationItem(method, _ string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			Item map[string]any `json:"item"`
		}
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return nil, err
		}
		if args.Item == nil {
			return nil, fmt.Errorf("%s", message("mcp.navigation.item_required"))
		}
		if err := s.validateAdvancedParams(args.Item); err != nil {
			return nil, err
		}
		if err := s.validateNavigationItemTargets(args.Item); err != nil {
			return nil, err
		}
		return s.navigationRequest(ctx, method, args.Item)
	}
}

func (s *server) validateNavigationItemTargets(item map[string]any) error {
	var validate func(any) error
	validate = func(value any) error {
		switch value := value.(type) {
		case map[string]any:
			for key, nested := range value {
				if key == "target" {
					if target, ok := nested.(string); ok && target != "" {
						if err := s.validateAdvancedURI(target); err != nil {
							return fmt.Errorf(message("mcp.navigation.unsafe"), err)
						}
					}
				}
				if err := validate(nested); err != nil {
					return err
				}
			}
		case []any:
			for _, nested := range value {
				if err := validate(nested); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return validate(item)
}

func (s *server) debugExport(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Categories []string `json:"categories,omitempty"`
	}
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	// Native/Lua library stubs can dwarf the user's workspace and exhaust the
	// bounded debug-export response. MCP exports the workspace documents only.
	params, err := json.Marshal(map[string]any{"categories": args.Categories, "workspaceOnly": true})
	if err != nil {
		return nil, err
	}
	result, err := s.request(ctx, "lugo/debugExport", params)
	if err != nil {
		return nil, err
	}
	var exported struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(result, &exported); err != nil {
		return nil, fmt.Errorf(message("mcp.navigation.decode"), err)
	}
	return textResult(exported.Content), nil
}

func (s *server) navigationRequest(ctx context.Context, method string, params map[string]any) (*mcp.CallToolResult, error) {
	data, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	result, err := s.request(ctx, method, data)
	if err != nil {
		return nil, err
	}
	return textResult(string(result)), nil
}
