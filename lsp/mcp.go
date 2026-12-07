package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/coalaura/plain"
)

// NewMCPWorkspace creates a synchronously indexed LSP workspace for the MCP
// adapter. It deliberately keeps the MCP transport separate from the LSP
// stdio transport while reusing the same parser, resolver, diagnostics and
// FiveM resource graph.
func NewMCPWorkspace(root string) (*Server, error) {
	return NewMCPWorkspaceWithOptions(root, defaultInitializationOptions())
}

// NewMCPWorkspaceWithOptions creates an MCP workspace with its initial
// configuration applied before the first workspace scan.
func NewMCPWorkspaceWithOptions(root string, options InitializationOptions) (*Server, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf(mcpMessage("lsp-mcp.resolve-root"), err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf(mcpMessage("lsp-mcp.stat-root"), err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf(mcpMessage("lsp-mcp.not-directory"), abs)
	}

	s := NewServer("mcp")
	s.locale = os.Getenv("LUGO_MCP_LOCALE")
	s.mcpWorkspace = true
	s.Reader = bufio.NewReader(strings.NewReader(""))
	s.Writer = io.Discard
	s.Log = plain.New(plain.WithTarget(io.Discard))
	s.RootURI = s.pathToURI(abs)
	s.lowerRootPath = strings.ToLower(abs)
	s.WorkspaceFolders = []string{s.RootURI}
	s.lowerWorkspaceFolders = []string{s.lowerRootPath}

	s.applyInitializationOptions(options)
	s.mcpOptions = options
	s.refreshWorkspace()

	return s, nil
}

// MCPDocumentURI converts a workspace path to the URI used by LSP methods.
func (s *Server) MCPDocumentURI(path string) string {
	return s.pathToURI(path)
}

// MCPSetWorkspaceFolders replaces the explicitly declared workspace folders
// for an MCP workspace. The primary root always remains included. Callers
// should pass only folders authorized by their host integration (for example,
// folders in a VS Code workspace); this method never discovers sibling roots.
func (s *Server) MCPSetWorkspaceFolders(folders []string) error {
	if s == nil || !s.mcpWorkspace {
		return fmt.Errorf("%s", mcpMessage("lsp-mcp.not-workspace"))
	}
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	primary, err := filepath.EvalSymlinks(s.uriToPath(s.RootURI))
	if err != nil {
		return fmt.Errorf(s.message("lsp-mcp.primary-root"), err)
	}
	primary, err = filepath.Abs(primary)
	if err != nil {
		return err
	}
	canonical := []string{primary}
	seen := map[string]struct{}{strings.ToLower(primary): {}}
	for i, folder := range folders {
		if strings.TrimSpace(folder) == "" {
			return fmt.Errorf(s.message("lsp-mcp.folder-empty"), i)
		}
		path, err := filepath.Abs(folder)
		if err != nil {
			return fmt.Errorf(s.message("lsp-mcp.folder-resolve"), i, err)
		}
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return fmt.Errorf(s.message("lsp-mcp.folder-resolve"), i, err)
		}
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			return fmt.Errorf(s.message("lsp-mcp.folder-not-directory"), i)
		}
		key := strings.ToLower(path)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		canonical = append(canonical, path)
	}
	current := make(map[string]string, len(s.WorkspaceFolders))
	for _, uri := range s.WorkspaceFolders {
		current[uri] = uri
	}
	wanted := make(map[string]struct{}, len(canonical))
	added := make([]WorkspaceFolder, 0, len(canonical))
	for _, path := range canonical {
		uri := s.pathToURI(path)
		wanted[uri] = struct{}{}
		if _, exists := current[uri]; !exists {
			added = append(added, WorkspaceFolder{URI: uri, Name: filepath.Base(path)})
		}
	}
	removed := make([]WorkspaceFolder, 0, len(current))
	for uri := range current {
		if _, exists := wanted[uri]; !exists {
			removed = append(removed, WorkspaceFolder{URI: uri})
		}
	}
	if len(added) == 0 && len(removed) == 0 {
		return nil
	}
	params, err := json.Marshal(DidChangeWorkspaceFoldersParams{Event: WorkspaceFoldersChangeEvent{Added: added, Removed: removed}})
	if err != nil {
		return err
	}
	s.handleMessageContext(withRecoverableMCPRequest(context.Background()), Request{RPC: "2.0", Method: "workspace/didChangeWorkspaceFolders", Params: params})
	return nil
}

// MCPApplyConfiguration applies Lugo initialization options to an MCP
// workspace and synchronously refreshes its index and diagnostics. The caller
// must merge partial option updates with its active configuration first.
func (s *Server) MCPApplyConfiguration(options InitializationOptions) {
	if s == nil {
		return
	}
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	s.applyInitializationOptions(options)
	s.mcpOptions = options
	s.refreshWorkspace()
}

// MCPConfiguration returns the effective options owned by this MCP workspace.
// The returned value is a copy so callers can safely merge partial updates.
func (s *Server) MCPConfiguration() InitializationOptions {
	if s == nil {
		return InitializationOptions{}
	}
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	options := s.mcpOptions
	options.LibraryPaths = append([]string(nil), options.LibraryPaths...)
	options.IgnoreGlobs = append([]string(nil), options.IgnoreGlobs...)
	options.KnownGlobals = append([]string(nil), options.KnownGlobals...)
	options.FrameworkAdapters = append([]FrameworkAdapterConfig(nil), options.FrameworkAdapters...)
	options.BannedSymbols = maps.Clone(options.BannedSymbols)
	options.SQLAdapters = append([]FiveMSQLAdapterMetadata(nil), options.SQLAdapters...)
	return options
}

// MCPNotifyContext dispatches a notification through the serialized LSP
// workspace handler without assigning a JSON-RPC ID or waiting for a reply.
func (s *Server) MCPNotifyContext(ctx context.Context, method string, params json.RawMessage) (resultErr error) {
	if s == nil {
		return fmt.Errorf("%s", mcpMessage("lsp-mcp.nil-workspace"))
	}
	if params == nil {
		params = json.RawMessage(`{}`)
	}
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()

	oldWriter := s.Writer
	s.Writer = io.Discard
	defer func() { s.Writer = oldWriter }()
	traceCtx, _ := StartSpan(ctx)
	RecordTelemetry(traceCtx, "lugo.mcp.lsp_notification.start", map[string]any{"method": method})
	defer func() {
		status := "ok"
		if resultErr != nil {
			status = "error"
		}
		RecordTelemetry(traceCtx, "lugo.mcp.lsp_notification.finish", map[string]any{"method": method, "status": status})
	}()
	s.handleMessageContext(withRecoverableMCPRequest(traceCtx), Request{RPC: "2.0", Method: method, Params: params})
	return nil
}

// MCPFiveMContracts returns the literal FiveM runtime surfaces discovered by
// the existing parser and asset scanners. It is read-only and deliberately
// avoids invoking diagnostics or changing resolver state.
func (s *Server) MCPFiveMContracts() FiveMContractSnapshot {
	if s == nil {
		return FiveMContractSnapshot{}
	}
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()

	uris := make([]string, 0, len(s.Documents))
	for uri := range s.Documents {
		uris = append(uris, uri)
	}
	sort.Strings(uris)
	snapshot := FiveMContractSnapshot{}
	eventSources, eventTargets := []FiveMContractSymbol{}, []FiveMContractSymbol{}
	convarSources, convarTargets := []FiveMContractSymbol{}, []FiveMContractSymbol{}
	nuiRoots := make(map[string]bool)
	nuiScans := newFiveMNUIContractScanCache()
	for _, uri := range uris {
		doc := s.Documents[uri]
		if doc == nil {
			continue
		}
		events := fiveMEventContractSymbols(doc)
		snapshot.Symbols = append(snapshot.Symbols, events...)
		for _, symbol := range events {
			if symbol.Direction == FiveMContractLuaToHost {
				eventSources = append(eventSources, symbol)
			} else {
				eventTargets = append(eventTargets, symbol)
			}
		}
		exports := fiveMExportContractSymbols(doc)
		snapshot.Symbols = append(snapshot.Symbols, exports...)
		convars := fiveMConvarContractSymbols(doc)
		snapshot.Symbols = append(snapshot.Symbols, convars...)
		for _, symbol := range convars {
			if symbol.Direction == FiveMContractLuaToHost {
				convarSources = append(convarSources, symbol)
			} else {
				convarTargets = append(convarTargets, symbol)
			}
		}
		if doc.IsFiveMManifest {
			if resource := s.parseFiveMManifest(doc); resource != nil && resource.Manifest != nil {
				for _, entry := range resource.Manifest.Entries {
					snapshot.Manifests = append(snapshot.Manifests, FiveMContractManifest{Name: entry.NormalizedName, Value: entry.Value, Location: FiveMContractLocation{URI: entry.SourceURI, Range: entry.ValueRange}})
				}
			}
		}
		if root := s.getDocResourceRoot(doc); root != "" && !nuiRoots[root] {
			nuiRoots[root] = true
			snapshot.Links = append(snapshot.Links, s.fiveMNUIContractLinksWithCache(doc, nuiScans)...)
		}
	}
	snapshot.Links = append(snapshot.Links, linkFiveMContractSymbols(eventSources, eventTargets, FiveMContractConfidenceHigh)...)
	snapshot.Links = append(snapshot.Links, linkFiveMContractSymbols(convarSources, convarTargets, FiveMContractConfidenceHigh)...)
	sort.Slice(snapshot.Symbols, func(i, j int) bool { return fiveMContractSymbolLess(snapshot.Symbols[i], snapshot.Symbols[j]) })
	sort.Slice(snapshot.Links, func(i, j int) bool {
		left, right := snapshot.Links[i], snapshot.Links[j]
		if fiveMContractSymbolLess(left.From, right.From) {
			return true
		}
		if fiveMContractSymbolLess(right.From, left.From) {
			return false
		}
		if fiveMContractSymbolLess(left.To, right.To) {
			return true
		}
		if fiveMContractSymbolLess(right.To, left.To) {
			return false
		}
		return left.Confidence < right.Confidence
	})
	sort.Slice(snapshot.Manifests, func(i, j int) bool {
		left, right := snapshot.Manifests[i], snapshot.Manifests[j]
		if left.Location.URI != right.Location.URI {
			return left.Location.URI < right.Location.URI
		}
		if left.Location.Range.Start.Line != right.Location.Range.Start.Line {
			return left.Location.Range.Start.Line < right.Location.Range.Start.Line
		}
		if left.Location.Range.Start.Character != right.Location.Range.Start.Character {
			return left.Location.Range.Start.Character < right.Location.Range.Start.Character
		}
		if left.Name != right.Name {
			return left.Name < right.Name
		}
		return left.Value < right.Value
	})
	return snapshot
}

func fiveMContractSymbolLess(left, right FiveMContractSymbol) bool {
	if left.Location.URI != right.Location.URI {
		return left.Location.URI < right.Location.URI
	}
	if left.Location.Range.Start.Line != right.Location.Range.Start.Line {
		return left.Location.Range.Start.Line < right.Location.Range.Start.Line
	}
	if left.Location.Range.Start.Character != right.Location.Range.Start.Character {
		return left.Location.Range.Start.Character < right.Location.Range.Start.Character
	}
	if left.Kind != right.Kind {
		return left.Kind < right.Kind
	}
	if left.Name != right.Name {
		return left.Name < right.Name
	}
	return left.Direction < right.Direction
}

// MCPDiagnostics computes diagnostics for one indexed document and returns
// the same publishDiagnostics payload used by LSP clients.
func (s *Server) MCPDiagnostics(uri string) (json.RawMessage, error) {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()

	if _, ok := s.Documents[uri]; !ok {
		return nil, fmt.Errorf(s.message("lsp-mcp.document-not-indexed"), uri)
	}
	var output bytes.Buffer
	oldWriter := s.Writer
	s.Writer = &output
	defer func() { s.Writer = oldWriter }()
	s.OpenFiles[uri] = true
	s.publishDiagnostics(uri)

	reader := bufio.NewReader(bytes.NewReader(output.Bytes()))
	for {
		message, err := readMessage(reader, s.locale)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf(s.message("lsp-mcp.read-diagnostics"), err)
		}
		var envelope struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(message, &envelope); err != nil {
			return nil, err
		}
		if envelope.Method == "textDocument/publishDiagnostics" {
			return envelope.Params, nil
		}
	}
	return json.RawMessage(`{"uri":"` + uri + `","diagnostics":[]}`), nil
}

// MCPRequest dispatches one LSP request against the indexed workspace and
// returns its JSON result. It is intentionally serialized because the LSP
// server reuses parser and response buffers for allocation-free operation.
func (s *Server) MCPRequest(method string, params json.RawMessage) (json.RawMessage, error) {
	return s.MCPRequestContext(context.Background(), method, params)
}

// MCPRequestContext dispatches an MCP-backed LSP request while preserving the
// caller's trace context across the LSP boundary.
func (s *Server) MCPRequestContext(ctx context.Context, method string, params json.RawMessage) (result json.RawMessage, resultErr error) {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()

	if s == nil {
		return nil, fmt.Errorf("%s", mcpMessage("lsp-mcp.nil-workspace"))
	}
	if params == nil {
		params = json.RawMessage(`{}`)
	}

	var output bytes.Buffer
	oldWriter := s.Writer
	s.Writer = &output
	defer func() { s.Writer = oldWriter }()

	traceCtx, _ := StartSpan(ctx)
	RecordTelemetry(traceCtx, "lugo.mcp.lsp_request.start", map[string]any{"method": method})
	started := time.Now()
	defer func() {
		status := "ok"
		if resultErr != nil {
			status = "error"
		}
		RecordTelemetry(traceCtx, "lugo.mcp.lsp_request.finish", map[string]any{"method": method, "status": status, "duration_ms": time.Since(started).Milliseconds()})
	}()
	s.handleMessageContext(withRecoverableMCPRequest(traceCtx), Request{
		RPC:    "2.0",
		Method: method,
		Params: params,
		ID:     json.RawMessage("1"),
	})

	reader := bufio.NewReader(bytes.NewReader(output.Bytes()))
	for {
		message, err := readMessage(reader, s.locale)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf(s.message("lsp-mcp.read-response"), err)
		}

		var envelope struct {
			ID     json.RawMessage `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *ResponseError  `json:"error"`
		}
		if err := json.Unmarshal(message, &envelope); err != nil {
			return nil, fmt.Errorf(s.message("lsp-mcp.decode-response"), err)
		}
		if string(envelope.ID) != "1" {
			continue
		}
		if envelope.Error != nil {
			return nil, fmt.Errorf(s.message("lsp-mcp.response-error"), envelope.Error.Code, envelope.Error.Message)
		}
		if envelope.Result == nil {
			return json.RawMessage("null"), nil
		}
		return envelope.Result, nil
	}

	resultErr = fmt.Errorf("%s", s.message("lsp-mcp.response-missing"))
	RecordTelemetry(traceCtx, "lugo.mcp.lsp_request.missing_response", map[string]any{
		"boundary":     "embedded_mcp",
		"method_class": mcpMethodClass(method),
		"status":       "missing_response",
	})
	return nil, resultErr
}
