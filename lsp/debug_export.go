package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"

	"github.com/FRFlo/lugo/ast"
	"github.com/FRFlo/lugo/lexer"
	"github.com/FRFlo/lugo/localization"
	"github.com/FRFlo/lugo/token"
)

const (
	debugExportCategoryTokens      = "tokens"
	debugExportCategoryIdentifiers = "identifiers"
	debugExportCategoryAST         = "ast"
	debugExportCategorySemantic    = "semantic"
	debugExportCategoryGlobalIndex = "globalIndex"
)

var debugExportDefaultCategories = []string{
	debugExportCategoryTokens,
	debugExportCategoryIdentifiers,
	debugExportCategoryAST,
	debugExportCategorySemantic,
	debugExportCategoryGlobalIndex,
}

type debugExportPayload struct {
	Metadata    debugExportMetadata       `json:"metadata"`
	Documents   []debugExportDocument     `json:"documents"`
	GlobalIndex []debugExportGlobalSymbol `json:"globalIndex,omitempty"`
}

type debugExportMetadata struct {
	ServerVersion    string   `json:"serverVersion"`
	RootURI          string   `json:"rootUri,omitempty"`
	WorkspaceFolders []string `json:"workspaceFolders,omitempty"`
	Categories       []string `json:"categories"`
	DocumentCount    int      `json:"documentCount"`
	IsIndexing       bool     `json:"isIndexing"`
}

type debugExportDocument struct {
	URI          string                      `json:"uri"`
	Path         string                      `json:"path,omitempty"`
	ModuleName   string                      `json:"moduleName,omitempty"`
	Hash         uint64                      `json:"hash"`
	SourceBytes  int                         `json:"sourceBytes"`
	LineCount    int                         `json:"lineCount"`
	Open         bool                        `json:"open"`
	IsWorkspace  bool                        `json:"isWorkspace"`
	IsLibrary    bool                        `json:"isLibrary"`
	IsMeta       bool                        `json:"isMeta"`
	IsFiveM      bool                        `json:"isFiveM"`
	FiveMProfile string                      `json:"fiveMProfile,omitempty"`
	Errors       []debugExportParseError     `json:"errors,omitempty"`
	Tokens       []debugExportToken          `json:"tokens,omitempty"`
	Identifiers  []debugExportIdentifier     `json:"identifiers,omitempty"`
	AST          []debugExportASTNode        `json:"ast,omitempty"`
	Comments     []debugExportToken          `json:"comments,omitempty"`
	Semantic     *debugExportSemanticSummary `json:"semantic,omitempty"`
}

type debugExportParseError struct {
	Message string `json:"message"`
	Start   uint32 `json:"start"`
	End     uint32 `json:"end"`
}

type debugExportToken struct {
	Index int    `json:"index"`
	Kind  string `json:"kind"`
	Start uint32 `json:"start"`
	End   uint32 `json:"end"`
	Text  string `json:"text,omitempty"`
}

type debugExportIdentifier struct {
	Index int    `json:"index"`
	Start uint32 `json:"start"`
	End   uint32 `json:"end"`
	Text  string `json:"text"`
}

type debugExportASTNode struct {
	ID     ast.NodeID `json:"id"`
	Kind   string     `json:"kind"`
	Start  uint32     `json:"start"`
	End    uint32     `json:"end"`
	Parent ast.NodeID `json:"parent,omitempty"`
	Left   ast.NodeID `json:"left,omitempty"`
	Right  ast.NodeID `json:"right,omitempty"`
	Extra  uint32     `json:"extra,omitempty"`
	Count  uint16     `json:"count,omitempty"`
	Flags  uint8      `json:"flags,omitempty"`
	Text   string     `json:"text,omitempty"`
}

type debugExportSemanticSummary struct {
	References      []debugExportNodeLink     `json:"references,omitempty"`
	GlobalRefs      []debugExportNodeRef      `json:"globalRefs,omitempty"`
	GlobalDefs      []debugExportNodeRef      `json:"globalDefs,omitempty"`
	LocalDefs       []debugExportNodeRef      `json:"localDefs,omitempty"`
	FieldDefs       []debugExportFieldDef     `json:"fieldDefs,omitempty"`
	PendingFields   []debugExportFieldRef     `json:"pendingFields,omitempty"`
	DuplicateLocals []debugExportNodeRef      `json:"duplicateLocals,omitempty"`
	ShadowedOuter   []debugExportShadowPair   `json:"shadowedOuter,omitempty"`
	Reassignments   []debugExportReassignment `json:"reassignments,omitempty"`
}

type debugExportNodeRef struct {
	Node ast.NodeID `json:"node"`
	Name string     `json:"name,omitempty"`
}

type debugExportNodeLink struct {
	Node   ast.NodeID `json:"node"`
	Target ast.NodeID `json:"target"`
	Name   string     `json:"name,omitempty"`
}

type debugExportFieldDef struct {
	Node         ast.NodeID `json:"node"`
	Name         string     `json:"name,omitempty"`
	ReceiverDef  ast.NodeID `json:"receiverDef,omitempty"`
	ReceiverName string     `json:"receiverName,omitempty"`
	ReceiverHash uint64     `json:"receiverHash,omitempty"`
	PropHash     uint64     `json:"propHash"`
}

type debugExportFieldRef struct {
	Node         ast.NodeID `json:"node"`
	Name         string     `json:"name,omitempty"`
	ReceiverDef  ast.NodeID `json:"receiverDef,omitempty"`
	ReceiverName string     `json:"receiverName,omitempty"`
	ReceiverHash uint64     `json:"receiverHash,omitempty"`
	PropHash     uint64     `json:"propHash"`
}

type debugExportShadowPair struct {
	Shadowing debugExportNodeRef `json:"shadowing"`
	Shadowed  debugExportNodeRef `json:"shadowed"`
}

type debugExportReassignment struct {
	NameHash uint64             `json:"nameHash"`
	Def      debugExportNodeRef `json:"def"`
	Value    debugExportNodeRef `json:"value"`
}

type debugExportGlobalSymbol struct {
	Resource      string     `json:"resource"`
	Name          string     `json:"name"`
	URI           string     `json:"uri"`
	NodeID        ast.NodeID `json:"nodeId"`
	Parent        string     `json:"parent,omitempty"`
	ReceiverHash  uint64     `json:"receiverHash,omitempty"`
	PropHash      uint64     `json:"propHash,omitempty"`
	IsRoot        bool       `json:"isRoot,omitempty"`
	IsDeprecated  bool       `json:"isDeprecated,omitempty"`
	DeprecatedMsg string     `json:"deprecatedMsg,omitempty"`
	HasLuaDoc     bool       `json:"hasLuaDoc,omitempty"`
	HasFiveM      bool       `json:"hasFiveM,omitempty"`
	HasExport     bool       `json:"hasExport,omitempty"`
}

func (s *Server) handleDebugExport(req Request) {
	var params DebugExportParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		recordDebugExportFailure("params", err)
		WriteMessage(s.Writer, Response{
			RPC: "2.0",
			ID:  req.ID,
			Error: ResponseError{
				Code:    -32602,
				Message: s.message("debug.invalid-params"),
			},
		})
		return
	}

	content, err := s.buildDebugExport(params)
	if err != nil {
		recordDebugExportFailure("build", err)
		WriteMessage(s.Writer, Response{
			RPC: "2.0",
			ID:  req.ID,
			Error: ResponseError{
				Code:    -32603,
				Message: s.message("debug.failed"),
			},
		})
		return
	}

	WriteMessage(s.Writer, Response{
		RPC:    "2.0",
		ID:     req.ID,
		Result: DebugExportResult{Content: content},
	})
}

func (s *Server) buildDebugExport(params DebugExportParams) (string, error) {
	categories := normalizeDebugExportCategories(params.Categories)
	selected := make(map[string]bool, len(categories))
	for _, category := range categories {
		selected[category] = true
	}

	docs := s.sortedDebugExportDocuments()
	if params.WorkspaceOnly {
		workspaceDocs := docs[:0]
		for _, doc := range docs {
			if doc.IsWorkspace {
				workspaceDocs = append(workspaceDocs, doc)
			}
		}
		docs = workspaceDocs
	}
	metadata := debugExportMetadata{
		ServerVersion:    s.Version,
		RootURI:          s.RootURI,
		WorkspaceFolders: slices.Clone(s.WorkspaceFolders),
		Categories:       categories,
		DocumentCount:    len(docs),
		IsIndexing:       s.IsIndexing,
	}

	// MarshalIndent on the complete payload retains every exported token, AST
	// node, and global symbol until encoding finishes. Build the same JSON in
	// order, retaining only the output and the current document. The writer
	// refuses the first byte beyond MaxFileSize so oversized exports stop early.
	var output bytes.Buffer
	writer := debugExportLimitedWriter{buffer: &output, limit: s.MaxFileSize}
	writeIndented := func(value any, prefix, indent string) error {
		encoded, err := json.MarshalIndent(value, prefix, indent)
		if err != nil {
			return err
		}
		_, err = writer.Write(encoded)
		return err
	}
	if _, err := writer.Write([]byte("{\n  \"metadata\": ")); err != nil {
		return "", debugExportSizeError(s.locale, s.MaxFileSize)
	}
	if err := writeIndented(metadata, "  ", "  "); err != nil {
		if err == errDebugExportTooLarge {
			return "", debugExportSizeError(s.locale, s.MaxFileSize)
		}
		return "", err
	}
	if _, err := writer.Write([]byte(",\n  \"documents\": [")); err != nil {
		return "", debugExportSizeError(s.locale, s.MaxFileSize)
	}

	omittedSources := 0
	for i, doc := range docs {
		source, omitted := debugExportDocumentSource(doc)
		if omitted {
			omittedSources++
		}
		if s.MaxFileSize > 0 && int64(len(source)) > s.MaxFileSize {
			return "", fmt.Errorf(s.message("debug.document-size"), doc.URI, s.MaxFileSize)
		}
		if i > 0 {
			if _, err := writer.Write([]byte(",")); err != nil {
				return "", debugExportSizeError(s.locale, s.MaxFileSize)
			}
		}
		if _, err := writer.Write([]byte("\n")); err != nil {
			return "", debugExportSizeError(s.locale, s.MaxFileSize)
		}
		if selected[debugExportCategoryAST] && doc.Tree != nil {
			if debugExportDefinitelyExceedsLimit(s.MaxFileSize, output.Len(), int64(len(doc.Tree.Nodes)), 40) || debugExportASTLowerBound(doc.Tree, source, s.MaxFileSize, output.Len()) {
				return "", debugExportSizeError(s.locale, s.MaxFileSize)
			}
		}
		if selected[debugExportCategoryTokens] || selected[debugExportCategoryIdentifiers] {
			if _, tooLarge := debugExportTokenLowerBound(source, selected[debugExportCategoryTokens], s.MaxFileSize, output.Len()); tooLarge {
				return "", debugExportSizeError(s.locale, s.MaxFileSize)
			}
		}
		docJSON, err := json.MarshalIndent(s.exportDebugDocument(doc, source, selected), "", "  ")
		if err == nil {
			docJSON = indentDebugExportJSON(docJSON, "    ")
			_, err = writer.Write(docJSON)
		}
		if err != nil {
			if err == errDebugExportTooLarge {
				return "", debugExportSizeError(s.locale, s.MaxFileSize)
			}
			return "", err
		}
	}
	if len(docs) > 0 {
		if _, err := writer.Write([]byte("\n  ")); err != nil {
			return "", debugExportSizeError(s.locale, s.MaxFileSize)
		}
	}
	if _, err := writer.Write([]byte("]")); err != nil {
		return "", debugExportSizeError(s.locale, s.MaxFileSize)
	}
	if omittedSources > 0 {
		RecordTelemetry(context.Background(), "lugo.debug_export.source_omitted", map[string]any{"count": omittedSources})
	}

	if selected[debugExportCategoryGlobalIndex] {
		globalSymbolCount, globalMinimumBytes := debugExportGlobalIndexMinimumBytes(s.GlobalIndex)
		if debugExportDefinitelyExceedsLimit(s.MaxFileSize, output.Len()+len(",\n  \"globalIndex\": "), globalSymbolCount, 20) {
			return "", debugExportSizeError(s.locale, s.MaxFileSize)
		}
		if s.MaxFileSize > 0 && int64(output.Len()+len(",\n  \"globalIndex\": "))+globalMinimumBytes > s.MaxFileSize {
			return "", debugExportSizeError(s.locale, s.MaxFileSize)
		}
		if globalSymbolCount > 0 {
			if _, err := writer.Write([]byte(",\n  \"globalIndex\": ")); err != nil {
				return "", debugExportSizeError(s.locale, s.MaxFileSize)
			}
			if err := writeIndented(s.exportDebugGlobalIndex(), "  ", "  "); err != nil {
				if err == errDebugExportTooLarge {
					return "", debugExportSizeError(s.locale, s.MaxFileSize)
				}
				return "", err
			}
		}
	}
	if _, err := writer.Write([]byte("\n}")); err != nil {
		return "", debugExportSizeError(s.locale, s.MaxFileSize)
	}
	return output.String(), nil
}

func debugExportDefinitelyExceedsLimit(limit int64, currentBytes int, count, minimumBytesPerEntry int64) bool {
	return limit > 0 && count > 0 && count > (limit-int64(currentBytes))/minimumBytesPerEntry
}

func debugExportTokenLowerBound(source []byte, includeAll bool, limit int64, currentBytes int) (int64, bool) {
	if limit <= 0 {
		return 0, false
	}
	lex := lexer.New(source)
	var count, escapedExtra int64
	for {
		tok := lex.Next()
		if tok.Kind == token.EOF {
			break
		}
		if !includeAll && tok.Kind != token.Ident {
			continue
		}
		count++
		if includeAll {
			for _, b := range tok.Text(source) {
				if b == '<' || b == '>' || b == '&' {
					escapedExtra += 5
				}
			}
		}
		// Mandatory JSON fields alone require at least 40 bytes per entry.
		if debugExportDefinitelyExceedsLimit(limit, currentBytes, count, 40) || int64(currentBytes)+count*40+escapedExtra > limit {
			return count, true
		}
	}
	return count, false
}

func debugExportASTLowerBound(tree *ast.Tree, source []byte, limit int64, currentBytes int) bool {
	if limit <= 0 {
		return false
	}
	minimum := int64(currentBytes) + int64(len(tree.Nodes))*40
	for _, node := range tree.Nodes {
		if node.Kind == ast.KindIdent && node.Start <= node.End && node.End <= uint32(len(source)) {
			// JSON string escaping never emits fewer bytes than valid UTF-8
			// source bytes; this excludes quotes and field syntax, so is only
			// a lower bound.
			minimum += int64(node.End - node.Start)
			if minimum > limit {
				return true
			}
		}
	}
	return minimum > limit
}

func debugExportGlobalIndexMinimumBytes(index *GlobalIndex) (int64, int64) {
	if index == nil {
		return 0, 0
	}
	index.mu.RLock()
	defer index.mu.RUnlock()
	var count, minimumBytes int64
	for resourceName, resource := range index.Resources {
		if resource == nil {
			continue
		}
		for _, table := range []SymbolTable{resource.Client, resource.Server, resource.Shared} {
			for _, entry := range table {
				if entry != nil {
					count++
					// The resource, name, and URI strings are mandatory in the
					// exported object. Their raw UTF-8 byte lengths are a lower
					// bound on the JSON representation; optional strings only
					// increase it.
					minimumBytes += 40 + int64(len(resourceName)) + int64(len(entry.Name)) + int64(len(entry.URI))
				}
			}
		}
	}
	return count, minimumBytes
}

func debugExportGlobalSymbolCount(index *GlobalIndex) int64 {
	count, _ := debugExportGlobalIndexMinimumBytes(index)
	return count
}

func indentDebugExportJSON(data []byte, prefix string) []byte {
	if len(data) == 0 || prefix == "" {
		return data
	}
	var indented bytes.Buffer
	indented.Grow(len(data) + len(prefix)*8)
	indented.WriteString(prefix)
	for _, b := range data {
		indented.WriteByte(b)
		if b == '\n' {
			indented.WriteString(prefix)
		}
	}
	return indented.Bytes()
}

var errDebugExportTooLarge = fmt.Errorf("debug export exceeds output limit")

type debugExportLimitedWriter struct {
	buffer *bytes.Buffer
	limit  int64
}

func (w debugExportLimitedWriter) Write(p []byte) (int, error) {
	if w.limit > 0 && int64(w.buffer.Len())+int64(len(p)) > w.limit {
		return 0, errDebugExportTooLarge
	}
	return w.buffer.Write(p)
}

func debugExportSizeError(locale string, limit int64) error {
	return fmt.Errorf(localization.Message(locale, "debug.export-size"), limit)
}

func normalizeDebugExportCategories(categories []string) []string {
	if len(categories) == 0 {
		return slices.Clone(debugExportDefaultCategories)
	}

	valid := map[string]bool{
		debugExportCategoryTokens:      true,
		debugExportCategoryIdentifiers: true,
		debugExportCategoryAST:         true,
		debugExportCategorySemantic:    true,
		debugExportCategoryGlobalIndex: true,
	}

	out := make([]string, 0, len(categories))
	seen := make(map[string]bool, len(categories))
	for _, category := range categories {
		if !valid[category] || seen[category] {
			continue
		}
		seen[category] = true
		out = append(out, category)
	}

	if len(out) == 0 {
		return slices.Clone(debugExportDefaultCategories)
	}

	return out
}

func (s *Server) sortedDebugExportDocuments() []*Document {
	if s == nil || len(s.Documents) == 0 {
		return nil
	}

	keys := make([]string, 0, len(s.Documents))
	for uri := range s.Documents {
		keys = append(keys, uri)
	}
	sort.Strings(keys)

	docs := make([]*Document, 0, len(keys))
	for _, uri := range keys {
		if doc := s.Documents[uri]; doc != nil {
			docs = append(docs, doc)
		}
	}

	return docs
}

func (s *Server) exportDebugDocument(doc *Document, source []byte, selected map[string]bool) debugExportDocument {
	lineCount := 0
	if doc.Tree != nil {
		lineCount = len(doc.Tree.LineOffsets)
	}

	out := debugExportDocument{
		URI:          doc.URI,
		Path:         doc.Path,
		ModuleName:   doc.ModuleName,
		Hash:         ast.HashBytes(source),
		SourceBytes:  len(source),
		LineCount:    lineCount,
		Open:         s.OpenFiles[doc.URI],
		IsWorkspace:  doc.IsWorkspace,
		IsLibrary:    doc.IsLibrary,
		IsMeta:       doc.IsMeta,
		IsFiveM:      doc.IsFiveMManifest || doc.FiveMProfile.IsResourceProfile(),
		FiveMProfile: debugExportFiveMProfile(doc.FiveMProfile),
	}

	if len(doc.Errors) > 0 {
		out.Errors = make([]debugExportParseError, 0, len(doc.Errors))
		for _, err := range doc.Errors {
			out.Errors = append(out.Errors, debugExportParseError{Message: localization.ParserMessage(s.locale, err.Message), Start: err.Start, End: err.End})
		}
	}

	if selected[debugExportCategoryTokens] && len(source) > 0 {
		out.Tokens = exportDebugTokens(source, false)
	}
	if selected[debugExportCategoryIdentifiers] && len(source) > 0 {
		out.Identifiers = exportDebugIdentifiers(source)
	}
	if selected[debugExportCategoryAST] && doc.Tree != nil {
		out.AST = exportDebugAST(doc, source)
		out.Comments = exportDebugComments(doc, source)
	}
	if selected[debugExportCategorySemantic] && doc.Resolver != nil {
		out.Semantic = exportDebugSemantic(doc, source)
	}

	return out
}

func debugExportDocumentSource(doc *Document) ([]byte, bool) {
	if doc == nil {
		return nil, true
	}
	if source := doc.Source(); len(source) > 0 {
		return source, false
	}
	if doc.Path == "" {
		return doc.Source(), doc.Source() == nil
	}

	file, err := os.Open(doc.Path)
	if err != nil {
		return nil, true
	}
	defer file.Close()

	// Read one byte beyond the configured limit so callers can reject an
	// oversized export before tokenizing it.
	limit := int64(DefaultMaxFileSize)
	if doc.Server != nil && doc.Server.MaxFileSize > 0 {
		limit = doc.Server.MaxFileSize
	}
	source, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(source)) > limit {
		return nil, true
	}
	return source, false
}

func recordDebugExportFailure(stage string, err error) {
	RecordTelemetry(context.Background(), "lugo.debug_export.failure", map[string]any{
		"stage":      stage,
		"error_type": fmt.Sprintf("%T", err),
	})
}

func exportDebugTokens(source []byte, identifiersOnly bool) []debugExportToken {
	lex := lexer.New(source)
	// Source bytes can greatly overestimate token count, especially for a
	// large comment or whitespace-only document.
	capacity := min(len(source)/64, 256)
	tokens := make([]debugExportToken, 0, capacity)
	for {
		tok := lex.Next()
		if tok.Kind == token.EOF {
			break
		}
		if identifiersOnly && tok.Kind != token.Ident {
			continue
		}

		tokens = append(tokens, debugExportToken{
			Index: len(tokens),
			Kind:  debugExportTokenKind(tok.Kind),
			Start: tok.Start,
			End:   tok.End,
			Text:  string(tok.Text(source)),
		})
	}

	return tokens
}

func exportDebugIdentifiers(source []byte) []debugExportIdentifier {
	tokens := exportDebugTokens(source, true)
	idents := make([]debugExportIdentifier, 0, len(tokens))
	for _, tok := range tokens {
		idents = append(idents, debugExportIdentifier{Index: len(idents), Start: tok.Start, End: tok.End, Text: tok.Text})
	}

	return idents
}

func exportDebugAST(doc *Document, source []byte) []debugExportASTNode {
	tree := doc.Tree
	if tree == nil {
		return nil
	}

	nodes := make([]debugExportASTNode, 0, len(tree.Nodes))
	for id, node := range tree.Nodes {
		entry := debugExportASTNode{
			ID:     ast.NodeID(id),
			Kind:   debugExportNodeKind(node.Kind),
			Start:  node.Start,
			End:    node.End,
			Parent: node.Parent,
			Left:   node.Left,
			Right:  node.Right,
			Extra:  node.Extra,
			Count:  uint16(node.Count),
			Flags:  node.Flags,
		}
		if node.Kind == ast.KindIdent && node.Start <= node.End && node.End <= uint32(len(source)) {
			entry.Text = string(source[node.Start:node.End])
		}
		nodes = append(nodes, entry)
	}

	return nodes
}

func exportDebugComments(doc *Document, source []byte) []debugExportToken {
	if doc.Tree == nil || len(doc.Tree.Comments) == 0 {
		return nil
	}

	comments := make([]debugExportToken, 0, len(doc.Tree.Comments))
	for _, comment := range doc.Tree.Comments {
		entry := debugExportToken{
			Index: len(comments),
			Kind:  debugExportTokenKind(comment.Kind),
			Start: comment.Start,
			End:   comment.End,
		}
		if comment.Start <= comment.End && comment.End <= uint32(len(source)) {
			entry.Text = string(comment.Text(source))
		}
		comments = append(comments, entry)
	}

	return comments
}

func exportDebugSemantic(doc *Document, source []byte) *debugExportSemanticSummary {
	r := doc.Resolver
	if r == nil {
		return nil
	}

	out := &debugExportSemanticSummary{}
	for node, target := range r.References {
		if target != ast.InvalidNode {
			out.References = append(out.References, debugExportNodeLink{Node: ast.NodeID(node), Target: target, Name: debugExportNodeName(doc, source, ast.NodeID(node))})
		}
	}
	sortDebugNodeLinks(out.References)
	out.GlobalRefs = exportDebugNodeRefs(doc, source, r.GlobalRefs)
	out.GlobalDefs = exportDebugNodeRefs(doc, source, r.GlobalDefs)
	out.LocalDefs = exportDebugNodeRefs(doc, source, r.LocalDefs)
	out.DuplicateLocals = exportDebugNodeRefs(doc, source, r.DuplicateLocals)

	for _, field := range r.FieldDefs {
		out.FieldDefs = append(out.FieldDefs, debugExportFieldDef{
			Node:         field.NodeID,
			Name:         debugExportNodeName(doc, source, field.NodeID),
			ReceiverDef:  field.ReceiverDef,
			ReceiverName: string(field.ReceiverName),
			ReceiverHash: field.ReceiverHash,
			PropHash:     field.PropHash,
		})
	}
	sortDebugFieldDefs(out.FieldDefs)

	for _, field := range r.PendingFields {
		out.PendingFields = append(out.PendingFields, debugExportFieldRef{
			Node:         field.PropNodeID,
			Name:         debugExportNodeName(doc, source, field.PropNodeID),
			ReceiverDef:  field.ReceiverDef,
			ReceiverName: string(field.ReceiverName),
			ReceiverHash: field.ReceiverHash,
			PropHash:     field.PropHash,
		})
	}
	sortDebugFieldRefs(out.PendingFields)

	for _, pair := range r.ShadowedOuter {
		out.ShadowedOuter = append(out.ShadowedOuter, debugExportShadowPair{
			Shadowing: debugExportNodeRef{Node: pair.Shadowing, Name: debugExportNodeName(doc, source, pair.Shadowing)},
			Shadowed:  debugExportNodeRef{Node: pair.Shadowed, Name: debugExportNodeName(doc, source, pair.Shadowed)},
		})
	}
	sortDebugShadowPairs(out.ShadowedOuter)

	for _, reassignment := range r.Reassignments {
		out.Reassignments = append(out.Reassignments, debugExportReassignment{
			NameHash: reassignment.NameHash,
			Def:      debugExportNodeRef{Node: reassignment.DefID, Name: debugExportNodeName(doc, source, reassignment.DefID)},
			Value:    debugExportNodeRef{Node: reassignment.ValID, Name: debugExportNodeName(doc, source, reassignment.ValID)},
		})
	}
	sortDebugReassignments(out.Reassignments)

	return out
}

func exportDebugNodeRefs(doc *Document, source []byte, ids []ast.NodeID) []debugExportNodeRef {
	if len(ids) == 0 {
		return nil
	}

	out := make([]debugExportNodeRef, 0, len(ids))
	for _, id := range ids {
		out = append(out, debugExportNodeRef{Node: id, Name: debugExportNodeName(doc, source, id)})
	}
	sortDebugNodeRefs(out)

	return out
}

func sortDebugNodeRefs(refs []debugExportNodeRef) {
	sort.SliceStable(refs, func(i, j int) bool {
		if refs[i].Node != refs[j].Node {
			return refs[i].Node < refs[j].Node
		}
		return refs[i].Name < refs[j].Name
	})
}

func sortDebugNodeLinks(links []debugExportNodeLink) {
	sort.SliceStable(links, func(i, j int) bool {
		if links[i].Node != links[j].Node {
			return links[i].Node < links[j].Node
		}
		if links[i].Target != links[j].Target {
			return links[i].Target < links[j].Target
		}
		return links[i].Name < links[j].Name
	})
}

func sortDebugFieldDefs(fields []debugExportFieldDef) {
	sort.SliceStable(fields, func(i, j int) bool {
		if fields[i].Node != fields[j].Node {
			return fields[i].Node < fields[j].Node
		}
		if fields[i].ReceiverDef != fields[j].ReceiverDef {
			return fields[i].ReceiverDef < fields[j].ReceiverDef
		}
		if fields[i].ReceiverHash != fields[j].ReceiverHash {
			return fields[i].ReceiverHash < fields[j].ReceiverHash
		}
		if fields[i].PropHash != fields[j].PropHash {
			return fields[i].PropHash < fields[j].PropHash
		}
		return fields[i].Name < fields[j].Name
	})
}

func sortDebugFieldRefs(fields []debugExportFieldRef) {
	sort.SliceStable(fields, func(i, j int) bool {
		if fields[i].Node != fields[j].Node {
			return fields[i].Node < fields[j].Node
		}
		if fields[i].ReceiverDef != fields[j].ReceiverDef {
			return fields[i].ReceiverDef < fields[j].ReceiverDef
		}
		if fields[i].ReceiverHash != fields[j].ReceiverHash {
			return fields[i].ReceiverHash < fields[j].ReceiverHash
		}
		if fields[i].PropHash != fields[j].PropHash {
			return fields[i].PropHash < fields[j].PropHash
		}
		return fields[i].Name < fields[j].Name
	})
}

func sortDebugShadowPairs(pairs []debugExportShadowPair) {
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].Shadowing.Node != pairs[j].Shadowing.Node {
			return pairs[i].Shadowing.Node < pairs[j].Shadowing.Node
		}
		if pairs[i].Shadowed.Node != pairs[j].Shadowed.Node {
			return pairs[i].Shadowed.Node < pairs[j].Shadowed.Node
		}
		if pairs[i].Shadowing.Name != pairs[j].Shadowing.Name {
			return pairs[i].Shadowing.Name < pairs[j].Shadowing.Name
		}
		return pairs[i].Shadowed.Name < pairs[j].Shadowed.Name
	})
}

func sortDebugReassignments(reassignments []debugExportReassignment) {
	sort.SliceStable(reassignments, func(i, j int) bool {
		if reassignments[i].NameHash != reassignments[j].NameHash {
			return reassignments[i].NameHash < reassignments[j].NameHash
		}
		if reassignments[i].Def.Node != reassignments[j].Def.Node {
			return reassignments[i].Def.Node < reassignments[j].Def.Node
		}
		return reassignments[i].Value.Node < reassignments[j].Value.Node
	})
}

func debugExportNodeName(doc *Document, source []byte, id ast.NodeID) string {
	if doc == nil || doc.Tree == nil || id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) || len(source) == 0 {
		return ""
	}

	node := doc.Tree.Nodes[id]
	if node.End > uint32(len(source)) || node.Start > node.End {
		return ""
	}

	return string(source[node.Start:node.End])
}

func (s *Server) exportDebugGlobalIndex() []debugExportGlobalSymbol {
	if s == nil || s.GlobalIndex == nil {
		return nil
	}

	symbols := make([]debugExportGlobalSymbol, 0)
	for resource, entry := range s.GlobalIndex.AllSymbols() {
		if entry == nil {
			continue
		}
		symbols = append(symbols, debugExportGlobalSymbol{
			Resource:      string(resource),
			Name:          string(entry.Name),
			URI:           entry.URI,
			NodeID:        entry.NodeID,
			Parent:        entry.Parent,
			ReceiverHash:  entry.Key.ReceiverHash,
			PropHash:      entry.Key.PropHash,
			IsRoot:        entry.IsRoot,
			IsDeprecated:  entry.IsDeprecated,
			DeprecatedMsg: entry.DeprecatedMsg,
			HasLuaDoc:     entry.LuaDoc != nil,
			HasFiveM:      entry.FiveM != nil,
			HasExport:     entry.Export != nil,
		})
	}

	sort.SliceStable(symbols, func(i, j int) bool {
		if symbols[i].Resource != symbols[j].Resource {
			return symbols[i].Resource < symbols[j].Resource
		}
		if symbols[i].Name != symbols[j].Name {
			return symbols[i].Name < symbols[j].Name
		}
		if symbols[i].URI != symbols[j].URI {
			return symbols[i].URI < symbols[j].URI
		}
		return symbols[i].NodeID < symbols[j].NodeID
	})

	return symbols
}

func debugExportFiveMProfile(profile FiveMExecutionProfile) string {
	return profile.Kind.String()
}

func debugExportTokenKind(kind token.Kind) string {
	switch kind {
	case token.Illegal:
		return "Illegal"
	case token.EOF:
		return "EOF"
	case token.Comment:
		return "Comment"
	case token.Ident:
		return "Ident"
	case token.Number:
		return "Number"
	case token.String:
		return "String"
	case token.BacktickString:
		return "BacktickString"
	case token.And:
		return "And"
	case token.Break:
		return "Break"
	case token.Do:
		return "Do"
	case token.Else:
		return "Else"
	case token.ElseIf:
		return "ElseIf"
	case token.End:
		return "End"
	case token.False:
		return "False"
	case token.For:
		return "For"
	case token.Function:
		return "Function"
	case token.Goto:
		return "Goto"
	case token.If:
		return "If"
	case token.In:
		return "In"
	case token.Local:
		return "Local"
	case token.Nil:
		return "Nil"
	case token.Not:
		return "Not"
	case token.Or:
		return "Or"
	case token.Repeat:
		return "Repeat"
	case token.Return:
		return "Return"
	case token.Then:
		return "Then"
	case token.True:
		return "True"
	case token.Until:
		return "Until"
	case token.While:
		return "While"
	case token.Plus:
		return "Plus"
	case token.Minus:
		return "Minus"
	case token.Asterisk:
		return "Asterisk"
	case token.Slash:
		return "Slash"
	case token.FloorSlash:
		return "FloorSlash"
	case token.Modulo:
		return "Modulo"
	case token.Caret:
		return "Caret"
	case token.Hash:
		return "Hash"
	case token.BitAnd:
		return "BitAnd"
	case token.BitOr:
		return "BitOr"
	case token.BitXor:
		return "BitXor"
	case token.ShiftLeft:
		return "ShiftLeft"
	case token.ShiftRight:
		return "ShiftRight"
	case token.Concat:
		return "Concat"
	case token.Eq:
		return "Eq"
	case token.NotEq:
		return "NotEq"
	case token.Less:
		return "Less"
	case token.LessEq:
		return "LessEq"
	case token.Greater:
		return "Greater"
	case token.GreaterEq:
		return "GreaterEq"
	case token.Assign:
		return "Assign"
	case token.LParen:
		return "LParen"
	case token.RParen:
		return "RParen"
	case token.LBrace:
		return "LBrace"
	case token.RBrace:
		return "RBrace"
	case token.LBrack:
		return "LBrack"
	case token.RBrack:
		return "RBrack"
	case token.DoubleColon:
		return "DoubleColon"
	case token.Semicolon:
		return "Semicolon"
	case token.Colon:
		return "Colon"
	case token.Comma:
		return "Comma"
	case token.Dot:
		return "Dot"
	case token.Vararg:
		return "Vararg"
	default:
		return fmt.Sprintf("Kind(%d)", kind)
	}
}

func debugExportNodeKind(kind ast.NodeKind) string {
	switch kind {
	case ast.KindInvalid:
		return "Invalid"
	case ast.KindFile:
		return "File"
	case ast.KindBlock:
		return "Block"
	case ast.KindLocalAssign:
		return "LocalAssign"
	case ast.KindAssign:
		return "Assign"
	case ast.KindIdent:
		return "Ident"
	case ast.KindNumber:
		return "Number"
	case ast.KindString:
		return "String"
	case ast.KindHashedString:
		return "HashedString"
	case ast.KindBinaryExpr:
		return "BinaryExpr"
	case ast.KindUnaryExpr:
		return "UnaryExpr"
	case ast.KindParenExpr:
		return "ParenExpr"
	case ast.KindNil:
		return "Nil"
	case ast.KindTrue:
		return "True"
	case ast.KindFalse:
		return "False"
	case ast.KindVararg:
		return "Vararg"
	case ast.KindFunctionExpr:
		return "FunctionExpr"
	case ast.KindTableExpr:
		return "TableExpr"
	case ast.KindIndexExpr:
		return "IndexExpr"
	case ast.KindMemberExpr:
		return "MemberExpr"
	case ast.KindCallExpr:
		return "CallExpr"
	case ast.KindRecordField:
		return "RecordField"
	case ast.KindIndexField:
		return "IndexField"
	case ast.KindMethodCall:
		return "MethodCall"
	case ast.KindMethodName:
		return "MethodName"
	case ast.KindExprList:
		return "ExprList"
	case ast.KindNameList:
		return "NameList"
	case ast.KindBreak:
		return "Break"
	case ast.KindReturn:
		return "Return"
	case ast.KindLabel:
		return "Label"
	case ast.KindGoto:
		return "Goto"
	case ast.KindDo:
		return "Do"
	case ast.KindWhile:
		return "While"
	case ast.KindRepeat:
		return "Repeat"
	case ast.KindIf:
		return "If"
	case ast.KindElseIf:
		return "ElseIf"
	case ast.KindElse:
		return "Else"
	case ast.KindForNum:
		return "ForNum"
	case ast.KindForIn:
		return "ForIn"
	case ast.KindLocalFunction:
		return "LocalFunction"
	case ast.KindFunctionStmt:
		return "FunctionStmt"
	default:
		return fmt.Sprintf("Kind(%d)", kind)
	}
}
