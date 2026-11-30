package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"

	"github.com/FRFlo/lugo/ast"
	"github.com/FRFlo/lugo/lsp"
	"github.com/FRFlo/lugo/parser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type astInspectArgs struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Character int    `json:"character"`
}

type astOperation struct {
	NodeID    uint32 `json:"nodeId"`
	Operation string `json:"operation"`
	Text      string `json:"text,omitempty"`
}

type astEditArgs struct {
	Path          string         `json:"path"`
	SourceHash    string         `json:"sourceHash"`
	SourceVersion *int           `json:"sourceVersion,omitempty"`
	Operations    []astOperation `json:"operations"`
	Files         []struct {
		Path          string         `json:"path"`
		SourceHash    string         `json:"sourceHash"`
		SourceVersion *int           `json:"sourceVersion,omitempty"`
		Operations    []astOperation `json:"operations"`
	} `json:"files,omitempty"`
}

type astEditFileResult struct {
	Path       string         `json:"path"`
	SourceHash string         `json:"sourceHash"`
	Preview    string         `json:"preview"`
	Edits      []lsp.TextEdit `json:"edits"`
}

func (s *server) registerASTTools(m *mcp.Server) {
	s.tool(m, &mcp.Tool{Name: "lugo_ast_inspect", Description: "Inspect the syntax tree node at a UTF-16 position; node IDs are valid only for the returned source snapshot.", InputSchema: schema(`{"type":"object","required":["path","line","character"],"properties":{"path":{"type":"string"},"line":{"type":"integer","minimum":0},"character":{"type":"integer","minimum":0}}}`)}, s.astInspect)
	s.tool(m, &mcp.Tool{Name: "lugo_ast_edit", Description: "Plan syntax-aware AST edits and return a validated WorkspaceEdit preview without writing files.", InputSchema: schema(`{"type":"object","oneOf":[{"required":["path","sourceHash","operations"]},{"required":["files"]}],"properties":{"path":{"type":"string"},"sourceHash":{"type":"string"},"sourceVersion":{"type":"integer","minimum":0},"operations":{"type":"array","items":{"$ref":"#/$defs/operation"}},"files":{"type":"array","minItems":1,"items":{"type":"object","required":["path","sourceHash","operations"],"properties":{"path":{"type":"string"},"sourceHash":{"type":"string"},"sourceVersion":{"type":"integer","minimum":0},"operations":{"type":"array","items":{"$ref":"#/$defs/operation"}}}}}},"$defs":{"operation":{"type":"object","required":["nodeId","operation"],"properties":{"nodeId":{"type":"integer","minimum":1},"operation":{"enum":["replace","delete","insertBefore","insertAfter"]},"text":{"type":"string"}}}}}`)}, s.astEdit)
}

// astDocumentLocked returns a document whose tree and source are stable while
// the caller holds workspaceMu for reading. Callers keep that lock until all
// AST accesses and version checks for the operation are complete.
func (s *server) astDocumentLocked(path string) (string, string, *lsp.Document, bool, error) {
	uri, key, diskPath, err := s.documentReference(path)
	if err != nil {
		return "", "", nil, false, err
	}
	doc := s.workspace.Documents[uri]
	if doc == nil || doc.Tree == nil {
		return "", "", nil, false, fmt.Errorf("Lua document is not indexed: %s", path)
	}
	_, overlay := s.overlayState().versions[key]
	if !overlay && isUntitledDocumentURI(uri) {
		_, overlay = importedUntitledDocument(s, uri)
	}
	source := doc.Source()
	if !overlay && diskPath != "" {
		disk, readErr := os.ReadFile(diskPath)
		if readErr != nil {
			return "", "", nil, false, readErr
		}
		if sourceHash(disk) != sourceHash(source) {
			return "", "", nil, false, fmt.Errorf("indexed source is stale; reindex before inspecting or editing")
		}
	}
	return uri, sourceHash(source), doc, overlay, nil
}

func (s *server) astInspect(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args astInspectArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	if args.Line < 0 || args.Character < 0 {
		return nil, fmt.Errorf("line and character must be non-negative")
	}
	s.workspaceMu.RLock()
	defer s.workspaceMu.RUnlock()
	_, hash, doc, overlay, err := s.astDocumentLocked(args.Path)
	if err != nil {
		return nil, err
	}
	tree := doc.Tree
	if args.Line >= len(tree.LineOffsets) {
		return nil, fmt.Errorf("position outside document")
	}
	offset := tree.Offset(uint32(args.Line), uint32(args.Character))
	if line, _ := tree.Position(offset); int(line) != args.Line {
		return nil, fmt.Errorf("position outside document")
	}
	id := tree.NodeAt(offset)
	if id == ast.InvalidNode {
		return nil, fmt.Errorf("no syntax node at position")
	}
	return astJSONResult(map[string]any{"sourceHash": hash, "sourceVersion": s.astVersionLocked(args.Path, overlay), "node": astNodeJSON(tree, id)})
}

func (s *server) astVersionLocked(path string, overlay bool) any {
	if !overlay {
		uri, _, _, err := s.documentReference(path)
		if err != nil || !isUntitledDocumentURI(uri) {
			return nil
		}
		if doc, ok := importedUntitledDocument(s, uri); ok {
			return doc.version
		}
		return nil
	}
	uri, key, _, _ := s.documentReference(path)
	if version, ok := s.overlayState().versions[key]; ok {
		return version
	}
	if doc, ok := importedUntitledDocument(s, uri); ok {
		return doc.version
	}
	return nil
}

func astJSONResult(value any) (*mcp.CallToolResult, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}, StructuredContent: json.RawMessage(data)}, nil
}

func astNodeJSON(tree *ast.Tree, id ast.NodeID) map[string]any {
	n := tree.Nodes[id]
	children := make([]uint32, 0, 2+int(n.Count))
	if n.Left != ast.InvalidNode {
		children = append(children, uint32(n.Left))
	}
	if n.Right != ast.InvalidNode {
		children = append(children, uint32(n.Right))
	}
	if n.Kind == ast.KindForIn && ast.NodeID(n.Extra) != ast.InvalidNode {
		children = append(children, n.Extra)
	}
	if n.Count > 0 && uint64(n.Extra)+uint64(n.Count) <= uint64(len(tree.ExtraList)) {
		for _, child := range tree.ExtraList[n.Extra:uint32(uint64(n.Extra)+uint64(n.Count))] {
			children = append(children, uint32(child))
		}
	}
	startLine, startCol := tree.Position(n.Start)
	endLine, endCol := tree.Position(n.End)
	return map[string]any{"id": uint32(id), "kind": astKindName(n.Kind), "parent": uint32(n.Parent), "children": children, "range": lsp.Range{Start: lsp.Position{Line: startLine, Character: startCol}, End: lsp.Position{Line: endLine, Character: endCol}}, "startByte": n.Start, "endByte": n.End, "text": string(tree.Source[n.Start:n.End])}
}

func astKindName(k ast.NodeKind) string {
	names := [...]string{"invalid", "file", "block", "localAssign", "assign", "ident", "number", "string", "hashedString", "binaryExpr", "unaryExpr", "parenExpr", "nil", "true", "false", "vararg", "functionExpr", "tableExpr", "indexExpr", "memberExpr", "callExpr", "recordField", "indexField", "methodCall", "methodName", "exprList", "nameList", "break", "return", "label", "goto", "do", "while", "repeat", "if", "elseIf", "else", "forNum", "forIn", "localFunction", "functionStmt"}
	if int(k) >= len(names) {
		return "unknown"
	}
	return names[k]
}

func (s *server) astEdit(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args astEditArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	files := args.Files
	if len(files) == 0 {
		files = append(files, struct {
			Path          string         `json:"path"`
			SourceHash    string         `json:"sourceHash"`
			SourceVersion *int           `json:"sourceVersion,omitempty"`
			Operations    []astOperation `json:"operations"`
		}{args.Path, args.SourceHash, args.SourceVersion, args.Operations})
	}
	result := make([]astEditFileResult, 0, len(files))
	changes := make(map[string][]lsp.TextEdit, len(files))
	hashes := make(map[string]string, len(files))
	// Keep every document in the multi-file operation on one workspace
	// generation. This also prevents Tree.Reset from mutating nodes while they
	// are being translated into edits.
	s.workspaceMu.RLock()
	defer s.workspaceMu.RUnlock()
	for _, file := range files {
		abs, hash, doc, overlay, err := s.astDocumentLocked(file.Path)
		if err != nil {
			return nil, err
		}
		if file.SourceHash == "" || hash != file.SourceHash {
			return nil, fmt.Errorf("source snapshot mismatch for %s", file.Path)
		}
		if overlay {
			version := s.astVersionLocked(file.Path, true).(int)
			if file.SourceVersion == nil || *file.SourceVersion != version {
				return nil, fmt.Errorf("open buffer version mismatch for %s", file.Path)
			}
		}
		tree := doc.Tree
		type byteEdit struct {
			start, end uint32
			text       string
		}
		byteEdits := make([]byteEdit, 0, len(file.Operations))
		for _, op := range file.Operations {
			if op.NodeID == 0 || int(op.NodeID) >= len(tree.Nodes) {
				return nil, fmt.Errorf("invalid node ID %d for %s", op.NodeID, file.Path)
			}
			n := tree.Nodes[op.NodeID]
			e := byteEdit{start: n.Start, end: n.End, text: op.Text}
			switch op.Operation {
			case "replace":
			case "delete":
				e.text = ""
			case "insertBefore":
				e.end = e.start
			case "insertAfter":
				e.start = e.end
			default:
				return nil, fmt.Errorf("unsupported AST operation %q", op.Operation)
			}
			byteEdits = append(byteEdits, e)
		}
		sort.Slice(byteEdits, func(i, j int) bool {
			if byteEdits[i].start != byteEdits[j].start {
				return byteEdits[i].start < byteEdits[j].start
			}
			return byteEdits[i].end < byteEdits[j].end
		})
		for i := 1; i < len(byteEdits); i++ {
			if byteEdits[i].start < byteEdits[i-1].end || (byteEdits[i].start == byteEdits[i-1].start && byteEdits[i].end == byteEdits[i-1].end) {
				return nil, fmt.Errorf("overlapping AST operations in %s", file.Path)
			}
		}
		preview := append([]byte(nil), tree.Source...)
		for i := len(byteEdits) - 1; i >= 0; i-- {
			e := byteEdits[i]
			preview = append(preview[:e.start], append([]byte(e.text), preview[e.end:]...)...)
		}
		checkTree := ast.NewTree(preview)
		p := parser.New(preview, checkTree, 100)
		p.Parse()
		if len(p.Errors) > 0 {
			return nil, fmt.Errorf("AST edits produce invalid Lua in %s: %s", file.Path, p.Errors[0].Message)
		}
		textEdits := make([]lsp.TextEdit, 0, len(byteEdits))
		for _, e := range byteEdits {
			sl, sc := tree.Position(e.start)
			el, ec := tree.Position(e.end)
			textEdits = append(textEdits, lsp.TextEdit{Range: lsp.Range{Start: lsp.Position{Line: sl, Character: sc}, End: lsp.Position{Line: el, Character: ec}}, NewText: e.text})
		}
		changes[abs] = textEdits
		hashes[file.Path] = hash
		result = append(result, astEditFileResult{Path: file.Path, SourceHash: hash, Preview: string(preview), Edits: textEdits})
	}
	return astJSONResult(map[string]any{"edit": lsp.WorkspaceEdit{Changes: changes}, "sourceHashes": hashes, "files": result, "applied": false})
}
