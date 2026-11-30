// Package mcpserver exposes Lugo's parser, LSP and FiveM workspace model as
// an MCP server. It is intentionally a single-workspace process: start one
// instance per project root.
package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/FRFlo/lugo/lsp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type traceContextKey struct{}

type traceContext struct {
	id     string
	parent string
}

type observability struct {
	enabled bool
	seq     atomic.Uint64
}

type server struct {
	workspace *lsp.Server
	root      string

	// workspaceMu protects direct reads of LSP workspace maps while reindexing
	// replaces the index. The LSP serializes requests internally, but summary
	// reads those maps directly.
	workspaceMu       sync.RWMutex
	freshnessMu       sync.Mutex
	freshness         workspaceFreshness
	observability     observability
	codeActionsMu     sync.Mutex
	issuedCodeActions map[string]issuedCodeAction
}

type issuedCodeAction struct {
	uri            string
	sourceHash     string
	overlayVersion int
}

type workspaceFreshness struct {
	Revision   string
	SourceHash string
	IndexedAt  string
}

type reindexArgs struct {
	Paths []string `json:"paths,omitempty"`
}

type toolArgs struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params,omitempty"`
}

type resolveCodeActionArgs struct {
	Action json.RawMessage `json:"action"`
}

type fileArgs struct {
	Path string `json:"path"`
}

type capabilityArgs struct {
	Path               string         `json:"path,omitempty"`
	Line               int            `json:"line,omitempty"`
	Character          int            `json:"character,omitempty"`
	EndLine            int            `json:"endLine,omitempty"`
	EndCharacter       int            `json:"endCharacter,omitempty"`
	Query              string         `json:"query,omitempty"`
	NewName            string         `json:"newName,omitempty"`
	IncludeDeclaration bool           `json:"includeDeclaration,omitempty"`
	Options            map[string]any `json:"options,omitempty"`
	Context            map[string]any `json:"context,omitempty"`
}

type fivemArgs struct {
	Resource string `json:"resource,omitempty"`
	Profile  string `json:"profile,omitempty"`
	Limit    *int   `json:"limit,omitempty"`
	Cursor   string `json:"cursor,omitempty"`
	Detail   *bool  `json:"detail,omitempty"`
}

type symbolContextArgs struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Character int    `json:"character"`
}

type fiveMContractOutput struct {
	Symbols   []fiveMContractSymbolOutput   `json:"symbols"`
	Links     []fiveMContractLinkOutput     `json:"links"`
	Manifests []fiveMContractManifestOutput `json:"manifests"`
}

type fiveMContractSymbolOutput struct {
	Name      string       `json:"name"`
	Kind      string       `json:"kind"`
	Location  lsp.Location `json:"location"`
	Profile   string       `json:"profile"`
	Direction string       `json:"direction"`
}

type fiveMContractLinkOutput struct {
	From       fiveMContractSymbolOutput `json:"from"`
	To         fiveMContractSymbolOutput `json:"to"`
	Confidence string                    `json:"confidence"`
}

type fiveMContractManifestOutput struct {
	Name     string       `json:"name"`
	Value    string       `json:"value"`
	Location lsp.Location `json:"location"`
}

type workspaceEditArgs struct {
	Edits          []workspaceFileEdits      `json:"edits"`
	Changes        map[string][]lsp.TextEdit `json:"changes,omitempty"`
	SourceHashes   map[string]string         `json:"sourceHashes,omitempty"`
	SourceVersions map[string]int            `json:"sourceVersions,omitempty"`
}

type workspaceFileEdits struct {
	Path         string         `json:"path"`
	SourceHash   string         `json:"sourceHash,omitempty"`
	Version      *int           `json:"version,omitempty"`
	ExpectedHash string         `json:"expectedHash,omitempty"`
	Hash         string         `json:"hash,omitempty"`
	Edits        []lsp.TextEdit `json:"edits"`
}

type locatedEdit struct {
	newText    string
	start, end int
	index      int
}

// Run keeps telemetry cleanup defer-safe before returning an error to the caller.
func Run(root string) (runErr error) {
	telemetry, telemetryErr := lsp.InitTelemetry("mcp")
	if telemetryErr != nil {
		log.Printf("telemetry initialization failed: %v", telemetryErr)
	}
	if telemetry != nil {
		defer telemetry.Close()
	}
	if telemetryOptedOut() {
		lsp.SetTelemetryEnabled(false)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			lsp.CapturePanic(recovered, "lugo-mcp.main")
			lsp.FlushTelemetry()
			runErr = fmt.Errorf("lugo-mcp panic: %T", recovered)
			return
		}
		if runErr != nil {
			lsp.RecordTelemetry(context.Background(), "lugo.mcp.lifecycle", map[string]any{"state": "failed", "error_type": fmt.Sprintf("%T", runErr)})
			lsp.FlushTelemetry()
		} else {
			lsp.RecordTelemetry(context.Background(), "lugo.mcp.lifecycle", map[string]any{"state": "stopped"})
		}
	}()
	lsp.RecordTelemetry(context.Background(), "lugo.mcp.lifecycle", map[string]any{"state": "started"})
	abs, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("resolve MCP workspace: %w", err)
	}
	workspace, err := NewWorkspaceWithInitialOptions(abs, os.Getenv("LUGO_MCP_OPTIONS"))
	if err != nil {
		return fmt.Errorf("initialize MCP workspace: %w", err)
	}
	// NewMCPWorkspace applies standalone LSP defaults, including telemetry=true.
	// Re-apply the MCP-specific opt-out after construction so it cannot be
	// accidentally overridden before the stdio server starts.
	if telemetryOptedOut() {
		lsp.SetTelemetryEnabled(false)
	}

	s, err := newServer(workspace, abs)
	if err != nil {
		return fmt.Errorf("initialize MCP server: %w", err)
	}
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "lugo-mcp", Version: "0.1.0"}, nil)
	s.instrumentProtocol(mcpServer)
	s.registerTools(mcpServer)
	s.registerResources(mcpServer)
	s.registerPrompts(mcpServer)
	if err := mcpServer.Run(context.Background(), &mcp.StdioTransport{}); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("run MCP transport: %w", err)
	}
	return nil
}

// instrumentProtocol observes every MCP method, including protocol lifecycle
// calls such as initialize and list operations which do not pass through a
// tool/resource handler. It intentionally records the method name only.
func (s *server) instrumentProtocol(m *mcp.Server) {
	m.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (result mcp.Result, err error) {
			ctx, _ = s.trace(ctx)
			started := time.Now()
			s.logBoundary(ctx, "protocol", method, "start", nil)
			defer func() {
				status := "ok"
				if err != nil {
					status = "error"
				}
				s.logBoundary(ctx, "protocol", method, status, err)
				trace, _ := ctx.Value(traceContextKey{}).(traceContext)
				fields := map[string]any{"method": method, "status": status, "duration_ms": time.Since(started).Milliseconds()}
				if err != nil {
					fields["error_type"] = fmt.Sprintf("%T", err)
				}
				lsp.RecordTelemetry(lsp.WithTraceContext(ctx, lsp.TraceContext{TraceID: trace.id, SpanID: trace.id}), "lugo.mcp.protocol.finish", fields)
			}()
			return next(ctx, method, req)
		}
	})
}

func (s *server) registerTools(m *mcp.Server) {
	s.registerDocumentTools(m)
	s.registerConfigurationTools(m)
	s.registerNavigationTools(m)
	s.registerLibraryTools(m)
	s.registerStatusTools(m)
	s.registerWorkspaceFixTools(m)
	s.registerASTTools(m)
	s.registerApplyEditTools(m)
	s.registerFileTools(m)
	fileSchema := schema(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"},"options":{"type":"object"}}}`)
	positionSchema := schema(`{"type":"object","required":["path","line","character"],"properties":{"path":{"type":"string"},"line":{"type":"integer","minimum":0},"character":{"type":"integer","minimum":0},"includeDeclaration":{"type":"boolean"}}}`)
	rangeSchema := schema(`{"type":"object","required":["path","line","character","endLine","endCharacter"],"properties":{"path":{"type":"string"},"line":{"type":"integer","minimum":0},"character":{"type":"integer","minimum":0},"endLine":{"type":"integer","minimum":0},"endCharacter":{"type":"integer","minimum":0},"options":{"type":"object"},"context":{"type":"object"}}}`)
	workspaceSchema := schema(`{"type":"object","required":["query"],"properties":{"query":{"type":"string"}}}`)
	renameSchema := schema(`{"type":"object","required":["path","line","character","newName"],"properties":{"path":{"type":"string"},"line":{"type":"integer","minimum":0},"character":{"type":"integer","minimum":0},"newName":{"type":"string"}}}`)
	workspaceOutputSchema := schema(`{"type":"object","required":["root","documents","resources"],"properties":{"root":{"type":"string"},"documents":{"type":"array","items":{"type":"string"}},"resources":{"type":"array","items":{"type":"object"}}}}`)
	objectOutputSchema := schema(`{"type":"object"}`)
	editSchema := schema(`{"type":"object","properties":{"edits":{"type":"array","items":{"type":"object","required":["path","edits"],"properties":{"path":{"type":"string"},"sourceHash":{"type":"string"},"version":{"type":"integer","minimum":0},"expectedHash":{"type":"string"},"edits":{"type":"array"}}}},"changes":{"type":"object"},"sourceHashes":{"type":"object"},"sourceVersions":{"type":"object","additionalProperties":{"type":"integer","minimum":0}}}}`)
	for _, capability := range []struct {
		name, method, description string
		input                     json.RawMessage
	}{
		{"lugo_hover", "textDocument/hover", "Get hover documentation and inferred type at a Lua position.", positionSchema},
		{"lugo_completion", "textDocument/completion", "Get context-aware Lua and FiveM completions at a position.", positionSchema},
		{"lugo_signature_help", "textDocument/signatureHelp", "Get function signature help at a call position.", positionSchema},
		{"lugo_definition", "textDocument/definition", "Find the definition at a Lua position.", positionSchema},
		{"lugo_type_definition", "textDocument/typeDefinition", "Find the type definition at a Lua position.", positionSchema},
		{"lugo_implementation", "textDocument/implementation", "Find implementations at a Lua position.", positionSchema},
		{"lugo_references", "textDocument/references", "Find references to the symbol at a Lua position.", positionSchema},
		{"lugo_document_symbols", "textDocument/documentSymbol", "List symbols declared in a Lua document.", fileSchema},
		{"lugo_workspace_symbols", "workspace/symbol", "Search symbols across the indexed workspace.", workspaceSchema},
		{"lugo_format", "textDocument/formatting", "Format a Lua document.", fileSchema},
		{"lugo_range_format", "textDocument/rangeFormatting", "Format a selected Lua range.", rangeSchema},
		{"lugo_rename", "textDocument/rename", "Prepare and apply a symbol rename as a WorkspaceEdit.", renameSchema},
		{"lugo_prepare_rename", "textDocument/prepareRename", "Check whether a symbol can be renamed and get its range.", positionSchema},
		{"lugo_code_actions", "textDocument/codeAction", "Get safe fixes and refactoring code actions.", rangeSchema},
		{"lugo_inlay_hints", "textDocument/inlayHint", "Get parameter names and inferred type inlay hints.", rangeSchema},
		{"lugo_semantic_tokens", "textDocument/semanticTokens/full", "Get semantic tokens for a Lua document.", fileSchema},
		{"lugo_folding_ranges", "textDocument/foldingRange", "Get foldable Lua and comment ranges.", fileSchema},
		{"lugo_selection_ranges", "textDocument/selectionRange", "Get syntax-aware selection expansion ranges.", positionSchema},
		{"lugo_code_lens", "textDocument/codeLens", "Get actionable code lenses.", fileSchema},
		{"lugo_document_links", "textDocument/documentLink", "Get links discovered in a Lua document.", fileSchema},
		{"lugo_prepare_call_hierarchy", "textDocument/prepareCallHierarchy", "Prepare call hierarchy items at a Lua position.", positionSchema},
	} {
		s.tool(m, &mcp.Tool{Name: capability.name, Description: capability.description, InputSchema: capability.input}, s.capability(capability.method))
	}
	s.tool(m, &mcp.Tool{
		Name:         "lugo_diagnostics",
		Description:  "Compute parser, Lua, type, and FiveM diagnostics for a workspace Lua file.",
		InputSchema:  schema(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"}}}`),
		OutputSchema: objectOutputSchema,
	}, s.diagnostics)
	s.tool(m, &mcp.Tool{
		Name:        "lugo_lsp_request_advanced",
		Description: "Advanced escape hatch for an arbitrary supported LSP method. Prefer the dedicated lugo_* capability tools whenever available.",
		InputSchema: schema(`{"type":"object","required":["method"],"properties":{"method":{"type":"string"},"params":{"type":"object"}}}`),
	}, s.lspRequest)
	s.tool(m, &mcp.Tool{
		Name:        "lugo_resolve_code_action",
		Description: "Resolve a deferred code action and return its workspace edit without changing files.",
		InputSchema: schema(`{"type":"object","required":["action"],"properties":{"action":{"type":"object"}}}`),
	}, s.resolveCodeAction)
	s.tool(m, &mcp.Tool{
		Name:         "lugo_workspace",
		Description:  "Summarize indexed Lua documents and FiveM resources in the active workspace.",
		InputSchema:  schema(`{"type":"object"}`),
		OutputSchema: workspaceOutputSchema,
	}, s.workspaceSummary)
	s.tool(m, &mcp.Tool{
		Name:         "lugo_symbol_context",
		Description:  "Get the hover, definition, and references for a symbol at a position.",
		InputSchema:  schema(`{"type":"object","required":["path","line","character"],"properties":{"path":{"type":"string"},"line":{"type":"integer","minimum":0},"character":{"type":"integer","minimum":0}}}`),
		OutputSchema: schema(`{"type":"object"}`),
	}, s.symbolContext)
	s.tool(m, &mcp.Tool{
		Name:         "lugo_workspace_status",
		Description:  "Return a deterministic status summary of the indexed workspace.",
		InputSchema:  schema(`{"type":"object"}`),
		OutputSchema: schema(`{"type":"object"}`),
	}, s.workspaceStatus)
	s.tool(m, &mcp.Tool{
		Name:        "lugo_fivem_resources",
		Description: "List FiveM resources, manifests, dependencies, profiles, and exports.",
		InputSchema: fivemListSchema,
	}, s.fivemResources)
	s.tool(m, &mcp.Tool{
		Name:        "lugo_fivem_events",
		Description: "List registered and triggered FiveM events across resources.",
		InputSchema: fivemListSchema,
	}, s.fivemEvents)
	s.tool(m, &mcp.Tool{
		Name:        "lugo_fivem_exports",
		Description: "List client and server FiveM exports across resources.",
		InputSchema: fivemListSchema,
	}, s.fivemExports)
	s.tool(m, &mcp.Tool{
		Name:         "lugo_fivem_contracts",
		Description:  "Return deterministic, read-only FiveM event, export, NUI, convar, and manifest contracts with source locations.",
		InputSchema:  schema(`{"type":"object"}`),
		OutputSchema: schema(`{"type":"object","required":["symbols","links","manifests"],"properties":{"symbols":{"type":"array","items":{"type":"object"}},"links":{"type":"array","items":{"type":"object"}},"manifests":{"type":"array","items":{"type":"object"}}}}`),
	}, s.fivemContracts)
	s.tool(m, &mcp.Tool{
		Name:         "lugo_validate_workspace_edit",
		Description:  "Validate a proposed workspace edit without changing files. Checks workspace-relative paths, source hashes, ranges, and overlaps.",
		InputSchema:  editSchema,
		OutputSchema: schema(`{"type":"object","required":["valid","files","errors"]}`),
	}, s.validateEdits)
	s.tool(m, &mcp.Tool{
		Name:         "lugo_preview_workspace_edit",
		Description:  "Preview a proposed workspace edit without changing files. Returns the resulting source only when validation succeeds.",
		InputSchema:  editSchema,
		OutputSchema: schema(`{"type":"object","required":["valid","files","errors"]}`),
	}, s.validateEdits)
	s.tool(m, &mcp.Tool{
		Name:         "lugo_reindex",
		Description:  "Reindex the active workspace, optionally requesting specific workspace-relative paths.",
		InputSchema:  schema(`{"type":"object","properties":{"paths":{"type":"array","items":{"type":"string"}}}}`),
		OutputSchema: schema(`{"type":"object","required":["revision","sourceHash","indexedAt","paths"]}`),
	}, s.reindex)
}

func (s *server) registerResources(m *mcp.Server) {
	m.AddResource(&mcp.Resource{
		URI:         "lugo://workspace/summary",
		Name:        "Workspace summary",
		Description: "Current indexed Lua documents and FiveM resources.",
		MIMEType:    "application/json",
	}, s.resource(func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		result, err := s.summary()
		if err != nil {
			return nil, err
		}
		data, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return nil, err
		}
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "lugo://workspace/summary", MIMEType: "application/json", Text: string(data)}}}, nil
	}, "summary"))
	m.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "lugo://workspace/document/{+path}",
		Name:        "Workspace document",
		Description: "Read a workspace-relative Lua document as text.",
		MIMEType:    "text/plain",
	}, s.resource(s.documentResource, "document"))
	m.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "lugo://workspace/resource/{name}",
		Name:        "FiveM resource metadata",
		Description: "Read metadata for a named FiveM resource as JSON.",
		MIMEType:    "application/json",
	}, s.resource(s.fivemResource, "fivem"))
}

func (s *server) documentResource(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	const prefix = "lugo://workspace/document/"
	if !strings.HasPrefix(req.Params.URI, prefix) {
		return nil, fmt.Errorf("invalid document resource URI")
	}
	path, err := url.PathUnescape(strings.TrimPrefix(req.Params.URI, prefix))
	if err != nil {
		return nil, fmt.Errorf("invalid document resource URI: %w", err)
	}
	file, err := s.readPath(path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: "text/plain", Text: string(data)}}}, nil
}

func (s *server) fivemResource(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	const prefix = "lugo://workspace/resource/"
	if !strings.HasPrefix(req.Params.URI, prefix) {
		return nil, fmt.Errorf("invalid resource URI")
	}
	name, err := url.PathUnescape(strings.TrimPrefix(req.Params.URI, prefix))
	if err != nil || name == "" || strings.Contains(name, "/") {
		return nil, fmt.Errorf("invalid resource URI")
	}
	result, err := s.summary()
	if err != nil {
		return nil, err
	}
	for _, resource := range result["resources"].([]map[string]any) {
		if resource["name"] != name {
			continue
		}
		data, err := json.MarshalIndent(resource, "", "  ")
		if err != nil {
			return nil, err
		}
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: "application/json", Text: string(data)}}}, nil
	}
	return nil, fmt.Errorf("FiveM resource %q not found", name)
}

func (s *server) registerPrompts(m *mcp.Server) {
	m.AddPrompt(&mcp.Prompt{
		Name:        "lugo_fivem_review",
		Description: "Review a FiveM Lua change using Lugo diagnostics and resource metadata.",
		Arguments:   []*mcp.PromptArgument{{Name: "path", Description: "Workspace-relative Lua file to review", Required: true}},
	}, s.prompt(func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		path := req.Params.Arguments["path"]
		return &mcp.GetPromptResult{Description: "Lugo FiveM review", Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: fmt.Sprintf("Review %s using lugo_diagnostics, lugo_hover, lugo_definition, lugo_references, and lugo_workspace. Report actionable issues and preserve existing behavior.", path)}}}}, nil
	}))
}

func schema(value string) json.RawMessage { return json.RawMessage(value) }

func telemetryOptedOut() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("LUGO_MCP_TELEMETRY"))) {
	case "0", "false", "off", "no":
		return true
	default:
		return false
	}
}

func (s *server) trace(ctx context.Context) (context.Context, string) {
	parent, _ := ctx.Value(traceContextKey{}).(traceContext)
	id := fmt.Sprintf("mcp-%016x", s.observability.seq.Add(1))
	return context.WithValue(ctx, traceContextKey{}, traceContext{id: id, parent: parent.id}), id
}

// logBoundary deliberately records only bounded metadata. Argument values,
// paths, URIs, and external MCP metadata never enter logs or analytics.
func (s *server) logBoundary(ctx context.Context, kind, name, status string, err error) {
	if !s.observability.enabled {
		return
	}
	trace, _ := ctx.Value(traceContextKey{}).(traceContext)
	fields := map[string]any{"event": "mcp_boundary", "kind": kind, "name": name, "status": status, "trace_id": trace.id}
	if trace.parent != "" {
		fields["parent_trace_id"] = trace.parent
	}
	if err != nil {
		fields["error_type"] = fmt.Sprintf("%T", err)
	}
	lsp.RecordTelemetry(lsp.WithTraceContext(ctx, lsp.TraceContext{TraceID: trace.id, SpanID: trace.id}), "lugo.mcp.boundary", fields)
	data, _ := json.Marshal(fields)
	log.Print(string(data))
}

func (s *server) tool(m *mcp.Server, tool *mcp.Tool, handler mcp.ToolHandler) {
	m.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (result *mcp.CallToolResult, err error) {
		ctx, _ = s.trace(ctx)
		s.logBoundary(ctx, "tool", tool.Name, "start", nil)
		defer func() {
			if recovered := recover(); recovered != nil {
				err = fmt.Errorf("mcp tool %s panicked", tool.Name)
				lsp.CapturePanicContext(ctx, recovered, "lugo-mcp.tool."+tool.Name)
			}
			status := "ok"
			if err != nil {
				status = "error"
			}
			s.logBoundary(ctx, "tool", tool.Name, status, err)
		}()
		if os.Getenv("LUGO_MCP_SYNC_DIR") != "" {
			state := s.snapshotState()
			state.requestMu.Lock()
			defer state.requestMu.Unlock()
			if err = s.importVSCodeSnapshot(ctx); err != nil {
				return nil, fmt.Errorf("import VS Code snapshot: %w", err)
			}
		}
		return handler(ctx, req)
	})
}

func (s *server) resource(handler mcp.ResourceHandler, kind string) mcp.ResourceHandler {
	return func(ctx context.Context, req *mcp.ReadResourceRequest) (result *mcp.ReadResourceResult, err error) {
		ctx, _ = s.trace(ctx)
		s.logBoundary(ctx, "resource", kind, "start", nil)
		defer func() {
			if recovered := recover(); recovered != nil {
				err = fmt.Errorf("mcp resource %s panicked", kind)
				lsp.CapturePanicContext(ctx, recovered, "lugo-mcp.resource."+kind)
			}
			status := "ok"
			if err != nil {
				status = "error"
			}
			s.logBoundary(ctx, "resource", kind, status, err)
		}()
		return handler(ctx, req)
	}
}

func (s *server) prompt(handler mcp.PromptHandler) mcp.PromptHandler {
	return func(ctx context.Context, req *mcp.GetPromptRequest) (result *mcp.GetPromptResult, err error) {
		ctx, _ = s.trace(ctx)
		s.logBoundary(ctx, "prompt", "lugo_fivem_review", "start", nil)
		defer func() {
			if recovered := recover(); recovered != nil {
				err = fmt.Errorf("mcp prompt panicked")
				lsp.CapturePanicContext(ctx, recovered, "lugo-mcp.prompt")
			}
			status := "ok"
			if err != nil {
				status = "error"
			}
			s.logBoundary(ctx, "prompt", "lugo_fivem_review", status, err)
		}()
		return handler(ctx, req)
	}
}

func (s *server) request(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	ctx, _ = s.trace(ctx)
	s.logBoundary(ctx, "lsp_request", method, "start", nil)
	trace, _ := ctx.Value(traceContextKey{}).(traceContext)
	lspCtx := lsp.WithTraceContext(ctx, lsp.TraceContext{TraceID: trace.id, SpanID: trace.id})
	result, err := s.workspace.MCPRequestContext(lspCtx, method, params)
	status := "ok"
	if err != nil {
		status = "error"
	}
	s.logBoundary(ctx, "lsp_request", method, status, err)
	return result, err
}

var fivemListSchema = schema(`{"type":"object","properties":{"resource":{"type":"string"},"limit":{"type":"integer","minimum":1},"cursor":{"type":"string"},"detail":{"type":"boolean"}}}`)

// FiveM list tools intentionally omit outputSchema. Their legacy response is
// an array when pagination is not requested and an object when it is. Pi
// validates every advertised outputSchema as an object-root schema and
// rejects the MCP-valid oneOf/array union before it can connect. Array-root
// responses are carried in the compatibility text block; paginated object
// responses still use structuredContent.

var advancedReadOnlyMethods = map[string]bool{
	"textDocument/hover": true, "textDocument/completion": true, "textDocument/signatureHelp": true,
	"textDocument/definition": true, "textDocument/typeDefinition": true, "textDocument/implementation": true,
	"textDocument/references": true, "textDocument/documentSymbol": true, "workspace/symbol": true,
	"textDocument/inlayHint": true, "textDocument/semanticTokens/full": true, "textDocument/foldingRange": true,
	"textDocument/selectionRange": true, "textDocument/codeLens": true, "textDocument/documentLink": true,
	"textDocument/prepareCallHierarchy": true,
}

func (s *server) lspRequest(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args toolArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	if args.Method == "" {
		return nil, fmt.Errorf("method is required")
	}
	if !advancedReadOnlyMethods[args.Method] {
		return nil, fmt.Errorf("advanced request method %q is not supported; only read-only methods are allowed", args.Method)
	}
	if err := s.validateAdvancedParams(args.Params); err != nil {
		return nil, err
	}
	params, err := json.Marshal(args.Params)
	if err != nil {
		return nil, err
	}
	result, err := s.request(ctx, args.Method, params)
	if err != nil {
		return nil, err
	}
	return textResult(string(result)), nil
}

// resolveCodeAction accepts only deferred actions from this workspace. The
// LSP resolver recomputes the edit from the current AST; the supplied action
// edit is never applied or trusted.
func (s *server) resolveCodeAction(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args resolveCodeActionArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	if len(args.Action) == 0 || !json.Valid(args.Action) {
		return nil, fmt.Errorf("action is required and must be a JSON object")
	}
	var action struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(args.Action, &action); err != nil || action.Data == nil {
		return nil, fmt.Errorf("action has no deferred resolution data")
	}
	uri, _ := action.Data["uri"].(string)
	if uri == "" {
		return nil, fmt.Errorf("action data has no document URI")
	}
	if err := s.validateAdvancedURI(uri); err != nil {
		return nil, err
	}
	parsed, _ := url.Parse(uri)
	path := filepath.FromSlash(parsed.Path)
	if len(path) >= 3 && path[0] == filepath.Separator && path[2] == ':' {
		path = path[1:]
	}
	resolvedPath, err := s.confinedPath(path)
	if err != nil {
		return nil, err
	}
	if uri != s.workspace.MCPDocumentURI(resolvedPath) {
		return nil, fmt.Errorf("action URI is not the canonical URI for a workspace document")
	}
	actionType, _ := action.Data["type"].(string)
	supported := map[string]bool{"invertCondition": true, "earlyReturn": true, "optimizeTableInsert": true, "convertMethodSig": true, "mergeNestedIf": true, "splitMultiAssign": true, "swapIfElse": true, "removeParen": true, "forNumToIpairs": true, "indexToMember": true, "memberToIndex": true}
	if !supported[actionType] {
		return nil, fmt.Errorf("action type %q cannot be resolved", actionType)
	}
	nodeID, ok := action.Data["nodeId"].(float64)
	if !ok || nodeID < 1 || nodeID != float64(uint64(nodeID)) {
		return nil, fmt.Errorf("action has an invalid node ID")
	}
	// Only resolve actions emitted by lugo_code_actions. Comparing the complete
	// serialized action prevents callers from changing its data or supplying a
	// hand-built node/type pair.
	var decodedAction any
	if err := json.Unmarshal(args.Action, &decodedAction); err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(decodedAction)
	if err != nil {
		return nil, err
	}
	key := sourceHash(canonical)
	s.workspaceMu.Lock()
	defer s.workspaceMu.Unlock()
	s.codeActionsMu.Lock()
	issued, exists := s.issuedCodeActions[key]
	s.codeActionsMu.Unlock()
	if !exists || issued.uri != uri {
		return nil, fmt.Errorf("action was not issued by lugo_code_actions or is no longer valid")
	}
	currentSource := s.workspace.Documents[uri]
	if currentSource == nil || sourceHash(currentSource.Source()) != issued.sourceHash {
		return nil, fmt.Errorf("action is stale; request fresh code actions")
	}
	currentOverlayVersion := 0
	if state, ok := documentOverlayStates.Load(s); ok {
		currentOverlayVersion = state.(*documentOverlayState).versions[filepath.ToSlash(filepath.Clean(resolvedPath))]
	}
	if currentOverlayVersion != issued.overlayVersion {
		return nil, fmt.Errorf("action is stale; request fresh code actions")
	}
	// For disk-backed documents, also detect edits made since indexing. The
	// indexed AST hash above remains the binding for the action; the disk hash
	// is an additional freshness check, never the action identity by itself.
	if currentOverlayVersion == 0 {
		diskSource, err := os.ReadFile(resolvedPath)
		if err != nil || sourceHash(diskSource) != issued.sourceHash {
			return nil, fmt.Errorf("action is stale; request fresh code actions")
		}
	}
	result, err := s.request(ctx, "codeAction/resolve", args.Action)
	if err != nil {
		return nil, err
	}
	return textResult(string(result)), nil
}

func (s *server) capability(method string) func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args capabilityArgs
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return nil, err
		}
		params := map[string]any{}
		if method == "workspace/symbol" {
			params["query"] = args.Query
		} else {
			uri, _, _, err := s.documentReference(args.Path)
			if err != nil {
				return nil, err
			}
			params["textDocument"] = map[string]string{"uri": uri}
			params["position"] = map[string]int{"line": args.Line, "character": args.Character}
		}
		switch method {
		case "textDocument/references":
			params["context"] = map[string]bool{"includeDeclaration": args.IncludeDeclaration}
		case "textDocument/rename":
			if args.NewName == "" {
				return nil, fmt.Errorf("newName is required for rename")
			}
			params["newName"] = args.NewName
		case "textDocument/inlayHint", "textDocument/semanticTokens/range":
			params["range"] = map[string]any{"start": map[string]int{"line": args.Line, "character": args.Character}, "end": map[string]int{"line": args.EndLine, "character": args.EndCharacter}}
		case "textDocument/formatting":
			params["options"] = formattingOptions(args.Options)
		case "textDocument/rangeFormatting":
			params["range"] = map[string]any{"start": map[string]int{"line": args.Line, "character": args.Character}, "end": map[string]int{"line": args.EndLine, "character": args.EndCharacter}}
			params["options"] = formattingOptions(args.Options)
		case "textDocument/codeAction":
			params["range"] = map[string]any{"start": map[string]int{"line": args.Line, "character": args.Character}, "end": map[string]int{"line": args.EndLine, "character": args.EndCharacter}}
			params["context"] = args.Context
		case "textDocument/selectionRange":
			params["positions"] = []map[string]int{{"line": args.Line, "character": args.Character}}
		}
		data, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		if method == "textDocument/codeAction" {
			s.workspaceMu.Lock()
			defer s.workspaceMu.Unlock()
		}
		result, err := s.request(ctx, method, data)
		if err != nil {
			return nil, err
		}
		if method == "textDocument/codeAction" {
			var actions []json.RawMessage
			if err := json.Unmarshal(result, &actions); err != nil {
				return nil, err
			}
			uri := params["textDocument"].(map[string]string)["uri"]
			doc := s.workspace.Documents[uri]
			if doc == nil {
				return nil, fmt.Errorf("document is no longer indexed")
			}
			hash := sourceHash(doc.Source())
			version := 0
			if state, ok := documentOverlayStates.Load(s); ok {
				version = state.(*documentOverlayState).versions[filepath.ToSlash(filepath.Clean(doc.Path))]
			}
			issued := make(map[string]issuedCodeAction, len(actions))
			for _, raw := range actions {
				var action struct {
					Data map[string]any `json:"data"`
				}
				if json.Unmarshal(raw, &action) != nil || action.Data == nil {
					continue
				}
				var decoded any
				if json.Unmarshal(raw, &decoded) != nil {
					continue
				}
				canonical, _ := json.Marshal(decoded)
				issued[sourceHash(canonical)] = issuedCodeAction{uri: uri, sourceHash: hash, overlayVersion: version}
			}
			s.codeActionsMu.Lock()
			if s.issuedCodeActions == nil {
				s.issuedCodeActions = make(map[string]issuedCodeAction)
			}
			for key, value := range issued {
				s.issuedCodeActions[key] = value
			}
			if len(s.issuedCodeActions) > 1024 {
				s.issuedCodeActions = issued
			}
			s.codeActionsMu.Unlock()
		}
		return textResult(string(result)), nil
	}
}

// formattingOptions supplies editor-friendly defaults only when MCP callers
// omit the optional options object. Explicit values are passed through so the
// LSP can continue to reject invalid formatting options.
func formattingOptions(options map[string]any) map[string]any {
	if options != nil {
		return options
	}

	return map[string]any{"tabSize": 4, "insertSpaces": true}
}

func (s *server) diagnostics(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args fileArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	uri, _, _, err := s.documentReference(args.Path)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	trace, _ := ctx.Value(traceContextKey{}).(traceContext)
	lspCtx := lsp.WithTraceContext(ctx, lsp.TraceContext{TraceID: trace.id, SpanID: trace.id})
	lsp.RecordTelemetry(lspCtx, "lugo.lsp.request.start", map[string]any{"method": "textDocument/publishDiagnostics"})
	s.workspaceMu.RLock()
	result, err := s.workspace.MCPDiagnostics(uri)
	s.workspaceMu.RUnlock()
	lsp.RecordTelemetry(lspCtx, "lugo.lsp.request.finish", map[string]any{"method": "textDocument/publishDiagnostics", "duration_ms": time.Since(start).Milliseconds()})
	if err != nil {
		return nil, err
	}
	return structuredResult(string(result)), nil
}

func (s *server) reindex(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args reindexArgs
	arguments := json.RawMessage(`{}`)
	if req != nil && req.Params != nil && len(req.Params.Arguments) != 0 {
		arguments = req.Params.Arguments
	}
	if err := json.Unmarshal(arguments, &args); err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(args.Paths))
	for _, name := range args.Paths {
		if _, err := s.documentPath(name); err != nil {
			return nil, err
		}
		paths = append(paths, filepath.ToSlash(filepath.Clean(name)))
	}
	// The LSP workspace currently exposes an atomic workspace refresh. Keep the
	// requested paths in the response so clients can use the same contract for
	// selective refreshes without making this operation mutate source files.
	s.workspaceMu.Lock()
	_, err := s.request(ctx, "lugo/reindex", json.RawMessage(`{}`))
	s.workspaceMu.Unlock()
	if err != nil {
		return nil, err
	}
	freshness, err := s.captureFreshness()
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}
	result := map[string]any{
		"revision": freshness.Revision, "sourceHash": freshness.SourceHash,
		"indexedSourceHash": freshness.Revision, "currentSourceHash": freshness.SourceHash,
		"indexedAt": freshness.IndexedAt, "lastIndexedAt": freshness.IndexedAt, "paths": paths,
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}

func (s *server) workspaceSummary(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	result, err := s.summary()
	if err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}

func (s *server) symbolContext(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args symbolContextArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	uri, _, _, err := s.documentReference(args.Path)
	if err != nil {
		return nil, err
	}
	position := map[string]int{"line": args.Line, "character": args.Character}
	request := func(method string) (json.RawMessage, error) {
		params := map[string]any{"textDocument": map[string]string{"uri": uri}, "position": position}
		if method == "textDocument/references" {
			params["context"] = map[string]bool{"includeDeclaration": true}
		}
		data, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		return s.request(ctx, method, data)
	}
	hover, err := request("textDocument/hover")
	if err != nil {
		return nil, err
	}
	definition, err := request("textDocument/definition")
	if err != nil {
		return nil, err
	}
	references, err := request("textDocument/references")
	if err != nil {
		return nil, err
	}
	result := map[string]any{
		"path":       args.Path,
		"position":   position,
		"hover":      json.RawMessage(hover),
		"definition": json.RawMessage(definition),
		"references": json.RawMessage(references),
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}

func (s *server) workspaceStatus(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	summary, err := s.summary()
	if err != nil {
		return nil, err
	}
	documents := make([]string, 0, len(summary["documents"].([]string)))
	for _, uri := range summary["documents"].([]string) {
		parsed, err := url.Parse(uri)
		if err != nil {
			return nil, fmt.Errorf("invalid indexed document URI: %s", uri)
		}
		if parsed.Scheme == "" {
			// Embedded standard-library documents are represented by virtual,
			// workspace-relative names rather than file URIs.
			rel := filepath.Clean(uri)
			if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
				return nil, fmt.Errorf("indexed document escapes workspace root: %s", uri)
			}
			documents = append(documents, filepath.ToSlash(rel))
			continue
		}
		if parsed.Scheme != "file" {
			return nil, fmt.Errorf("invalid indexed document URI: %s", uri)
		}
		path := filepath.FromSlash(parsed.Path)
		if len(path) >= 3 && path[0] == filepath.Separator && path[2] == ':' {
			path = path[1:]
		}
		rel, ok := s.declaredDocumentPath(path)
		if !ok {
			return nil, fmt.Errorf("indexed document escapes workspace root: %s", uri)
		}
		documents = append(documents, filepath.ToSlash(rel))
	}
	sort.Strings(documents)
	resources := summary["resources"].([]map[string]any)
	freshness, err := s.currentFreshness()
	if err != nil {
		return nil, err
	}
	result := map[string]any{
		"root":              s.root,
		"documentCount":     len(documents),
		"documents":         documents,
		"resourceCount":     len(resources),
		"revision":          freshness.Revision,
		"indexedRevision":   freshness.Revision,
		"sourceHash":        freshness.SourceHash,
		"indexedSourceHash": freshness.Revision,
		"currentSourceHash": freshness.SourceHash,
		"indexedAt":         freshness.IndexedAt,
		"lastIndexedAt":     freshness.IndexedAt,
		"fresh":             freshness.Revision == freshness.SourceHash,
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}

func (s *server) fivemResources(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args fivemArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	result, err := s.summary()
	if err != nil {
		return nil, err
	}
	if args.Resource != "" {
		filtered := make([]map[string]any, 0, 1)
		for _, resource := range result["resources"].([]map[string]any) {
			if resource["name"] == args.Resource {
				filtered = append(filtered, resource)
			}
		}
		result["resources"] = filtered
	}
	items := result["resources"].([]map[string]any)
	data, err := marshalFivemList(items, args, func(item map[string]any) map[string]any {
		return map[string]any{"name": item["name"]}
	})
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}

func (s *server) fivemEvents(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args fivemArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	type eventRow struct {
		resource string
		name     string
		kind     int
		uri      string
		kindSort string
	}
	result := make([]eventRow, 0)
	// The resource graph's handler/trigger slices are not populated by the
	// current indexer. Document.FiveMEvents is the canonical parsed source.
	// Hold the workspace snapshot stable while matching documents to resources;
	// reindex takes the write lock before replacing these maps and documents.
	s.workspaceMu.RLock()
	if graph := s.workspace.FiveMResourceGraph; graph != nil {
		for uri, doc := range s.workspace.Documents {
			if doc == nil {
				continue
			}
			node := fiveMResourceNodeForURI(graph, uri)
			if node == nil || node.Resource.Name == "" || args.Resource != "" && args.Resource != node.Resource.Name {
				continue
			}
			for _, event := range doc.FiveMEvents {
				kind := int(event.Kind)
				result = append(result, eventRow{resource: node.Resource.Name, name: event.Name, uri: uri, kind: kind, kindSort: fmt.Sprint(kind)})
			}
		}
	}
	s.workspaceMu.RUnlock()
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.resource != b.resource {
			return a.resource < b.resource
		}
		if a.name != b.name {
			return a.name < b.name
		}
		if a.kindSort != b.kindSort {
			return a.kindSort < b.kindSort
		}
		if a.uri != b.uri {
			return a.uri < b.uri
		}
		return false
	})
	start := 0
	if args.Cursor != "" {
		if _, err := fmt.Sscanf(args.Cursor, "%d", &start); err != nil || start < 0 {
			return nil, fmt.Errorf("cursor must be a non-negative integer")
		}
	}
	limit := len(result)
	if args.Limit != nil {
		if *args.Limit < 1 {
			return nil, fmt.Errorf("limit must be at least 1")
		}
		limit = *args.Limit
	}
	if start > len(result) {
		start = len(result)
	}
	end := len(result)
	if limit < len(result)-start {
		end = start + limit
	}
	page := make([]map[string]any, end-start)
	for i, row := range result[start:end] {
		page[i] = map[string]any{"resource": row.resource, "name": row.name, "uri": row.uri, "kind": row.kind}
	}
	if args.Detail != nil && !*args.Detail {
		for i, row := range result[start:end] {
			page[i] = map[string]any{"resource": row.resource, "name": row.name, "kind": row.kind}
		}
	}
	if args.Limit == nil && args.Cursor == "" && args.Detail == nil {
		data, err := json.MarshalIndent(page, "", "  ")
		if err != nil {
			return nil, err
		}
		return structuredResult(string(data)), nil
	}
	next := ""
	if end < len(result) {
		next = fmt.Sprintf("%d", end)
	}
	data, err := json.MarshalIndent(map[string]any{"items": page, "nextCursor": next, "truncated": end < len(result), "hasMore": end < len(result), "total": len(result)}, "", "  ")
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}

// fiveMResourceNodeForURI finds the nearest resource root by walking URI
// parents. Resource roots and documents use the same URI representation, so
// this preserves escaped path segments and avoids decoding slash characters
// that belong to a URI component. Walking from the document upward also makes
// a nested resource win over its parent in O(path depth) map lookups.
func fiveMResourceNodeForURI(graph *lsp.FiveMResourceGraph, uri string) *lsp.FiveMResourceGraphNode {
	if graph == nil {
		return nil
	}
	for candidate := uri; candidate != ""; {
		if node := graph.ByRoot[candidate]; node != nil && node.Resource != nil {
			return node
		}
		slash := strings.LastIndexByte(candidate, '/')
		if slash < 0 {
			break
		}
		candidate = candidate[:slash]
	}
	return nil
}

func (s *server) fivemContracts(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s.workspaceMu.RLock()
	snapshot := s.workspace.MCPFiveMContracts()
	s.workspaceMu.RUnlock()
	result := fiveMContractOutput{
		Symbols:   make([]fiveMContractSymbolOutput, len(snapshot.Symbols)),
		Links:     make([]fiveMContractLinkOutput, len(snapshot.Links)),
		Manifests: make([]fiveMContractManifestOutput, len(snapshot.Manifests)),
	}
	for i, symbol := range snapshot.Symbols {
		result.Symbols[i] = contractSymbolOutput(symbol)
	}
	for i, link := range snapshot.Links {
		result.Links[i] = fiveMContractLinkOutput{From: contractSymbolOutput(link.From), To: contractSymbolOutput(link.To), Confidence: contractConfidence(link.Confidence)}
	}
	for i, manifest := range snapshot.Manifests {
		result.Manifests[i] = fiveMContractManifestOutput{Name: manifest.Name, Value: manifest.Value, Location: lsp.Location{URI: manifest.Location.URI, Range: manifest.Location.Range}}
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}

func contractSymbolOutput(symbol lsp.FiveMContractSymbol) fiveMContractSymbolOutput {
	return fiveMContractSymbolOutput{Name: symbol.Name, Kind: string(symbol.Kind), Location: lsp.Location{URI: symbol.Location.URI, Range: symbol.Location.Range}, Profile: symbol.Profile.String(), Direction: string(symbol.Direction)}
}

func contractConfidence(confidence lsp.FiveMContractConfidence) string {
	switch confidence {
	case lsp.FiveMContractConfidenceLow:
		return "low"
	case lsp.FiveMContractConfidenceMedium:
		return "medium"
	case lsp.FiveMContractConfidenceHigh:
		return "high"
	default:
		return "unknown"
	}
}

func (s *server) fivemExports(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args fivemArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0)
	s.workspaceMu.RLock()
	if graph := s.workspace.FiveMResourceGraph; graph != nil {
		for name, node := range graph.ByName {
			if args.Resource != "" && args.Resource != name || node == nil || node.Resource == nil {
				continue
			}
			result = append(result, map[string]any{"resource": name, "client": node.Resource.ClientExports, "server": node.Resource.ServerExports})
		}
	}
	s.workspaceMu.RUnlock()
	sort.Slice(result, func(i, j int) bool { return result[i]["resource"].(string) < result[j]["resource"].(string) })
	data, err := marshalFivemList(result, args, func(item map[string]any) map[string]any {
		return map[string]any{"resource": item["resource"]}
	})
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}

func marshalFivemList(items []map[string]any, args fivemArgs, compact func(map[string]any) map[string]any) ([]byte, error) {
	// Preserve the original array contract when pagination/detail was not requested.
	if args.Limit == nil && args.Cursor == "" && args.Detail == nil {
		return json.MarshalIndent(items, "", "  ")
	}
	start := 0
	if args.Cursor != "" {
		if _, err := fmt.Sscanf(args.Cursor, "%d", &start); err != nil || start < 0 {
			return nil, fmt.Errorf("cursor must be a non-negative integer")
		}
	}
	limit := len(items)
	if args.Limit != nil {
		if *args.Limit < 1 {
			return nil, fmt.Errorf("limit must be at least 1")
		}
		limit = *args.Limit
	}
	if start > len(items) {
		start = len(items)
	}
	end := len(items)
	if limit < len(items)-start {
		end = start + limit
	}
	page := make([]map[string]any, end-start)
	copy(page, items[start:end])
	if args.Detail != nil && !*args.Detail {
		for i, item := range page {
			page[i] = compact(item)
		}
	}
	next := ""
	if end < len(items) {
		next = fmt.Sprintf("%d", end)
	}
	return json.MarshalIndent(map[string]any{
		"items": page, "nextCursor": next, "truncated": end < len(items),
		"hasMore": end < len(items), "total": len(items),
	}, "", "  ")
}

// newServer records the source revision that was indexed by NewMCPWorkspace.
// Status queries must never establish the indexed revision: by then files may
// already have changed on disk.
func newServer(workspace *lsp.Server, root string) (*server, error) {
	s := &server{workspace: workspace, root: root}
	s.observability.enabled = !telemetryOptedOut()
	if _, err := s.captureFreshness(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *server) currentFreshness() (workspaceFreshness, error) {
	// Hashing walks and reads workspace files, so do it before taking the
	// freshness mutex. This keeps status snapshots responsive during slow I/O.
	current, err := s.workspaceFreshnessHash()
	if err != nil {
		return workspaceFreshness{}, err
	}
	s.freshnessMu.Lock()
	if s.freshness.IndexedAt == "" {
		// Keep direct server construction backward compatible for embedders. The
		// command path always uses newServer, which captures at creation time.
		s.freshness = workspaceFreshness{Revision: current, IndexedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	}
	indexed := s.freshness
	s.freshnessMu.Unlock()
	return workspaceFreshness{Revision: indexed.Revision, SourceHash: current, IndexedAt: indexed.IndexedAt}, nil
}

func (s *server) captureFreshness() (workspaceFreshness, error) {
	hash, err := s.workspaceFreshnessHash()
	if err != nil {
		return workspaceFreshness{}, err
	}
	s.freshnessMu.Lock()
	s.freshness = workspaceFreshness{Revision: hash, SourceHash: hash, IndexedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	result := s.freshness
	s.freshnessMu.Unlock()
	return result, nil
}

// declaredRoots returns only the folders explicitly configured on the LSP
// workspace. The primary root is always present; no sibling discovery occurs.
func (s *server) declaredRoots() []string {
	s.workspaceMu.RLock()
	defer s.workspaceMu.RUnlock()
	return s.declaredRootsLocked()
}

// declaredRootsLocked reads workspace folders while the caller holds either
// workspaceMu for reading or writing. Keep lock ownership explicit so callers
// doing an atomic workspace operation do not recursively acquire the RWMutex.
func (s *server) declaredRootsLocked() []string {
	if s.workspace == nil {
		return []string{s.root}
	}
	folders := append([]string(nil), s.workspace.WorkspaceFolders...)
	if len(folders) == 0 {
		return []string{s.root}
	}
	roots := make([]string, 0, len(folders))
	for _, uri := range folders {
		parsed, err := url.Parse(uri)
		if err == nil && parsed.Scheme == "file" {
			path := filepath.FromSlash(parsed.Path)
			if len(path) >= 3 && path[0] == filepath.Separator && path[2] == ':' {
				path = path[1:]
			}
			roots = append(roots, path)
		}
	}
	return roots
}

func (s *server) workspaceFreshnessHash() (string, error) {
	roots := s.declaredRoots()
	if len(roots) == 1 {
		return mcpFreshnessSourceHash(roots[0])
	}
	var entries []string
	for _, root := range roots {
		hash, err := mcpFreshnessSourceHash(root)
		if err != nil {
			return "", err
		}
		entries = append(entries, filepath.Clean(root)+"\x00"+hash)
	}
	sort.Strings(entries)
	return sourceHash([]byte(strings.Join(entries, "\n"))), nil
}

func (s *server) declaredDocumentPath(path string) (string, bool) {
	for _, root := range s.declaredRoots() {
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			if filepath.Clean(root) == filepath.Clean(s.root) {
				return filepath.ToSlash(rel), true
			}
			selector := s.declaredRootSelector(root)
			return filepath.ToSlash(filepath.Join("@"+selector, rel)), true
		}
	}
	return "", false
}

// declaredRootSelector keeps the historical @folder form when it uniquely
// identifies a secondary root. Duplicate basenames receive stable numeric
// suffixes ordered by their cleaned root paths.
func (s *server) declaredRootSelector(root string) string {
	return s.declaredRootSelectorFromRoots(root, s.declaredRoots())
}

func (s *server) declaredRootSelectorFromRoots(root string, declaredRoots []string) string {
	root = filepath.Clean(root)
	var roots []string
	counts := make(map[string]int)
	for _, candidate := range declaredRoots {
		candidate = filepath.Clean(candidate)
		if candidate != filepath.Clean(s.root) {
			roots = append(roots, candidate)
			counts[filepath.Base(candidate)]++
		}
	}
	sort.Strings(roots)
	reserved := make(map[string]bool)
	for base, count := range counts {
		if count == 1 {
			reserved[base] = true
		}
	}
	assigned := make(map[string]string, len(roots))
	used := make(map[string]bool, len(roots))
	for _, candidate := range roots {
		base := filepath.Base(candidate)
		if counts[base] == 1 {
			assigned[candidate] = base
			used[base] = true
		}
	}
	for i, candidate := range roots {
		base := filepath.Base(candidate)
		if counts[base] == 1 {
			continue
		}
		selector := fmt.Sprintf("%s#%d", base, i+1)
		for reserved[selector] || used[selector] {
			selector += "#"
		}
		assigned[candidate] = selector
		used[selector] = true
	}
	return assigned[root]
}

func (s *server) declaredRootForSelector(selector string) (string, bool) {
	return s.declaredRootForSelectorFromRoots(selector, s.declaredRoots())
}

func (s *server) declaredRootForSelectorFromRoots(selector string, declaredRoots []string) (string, bool) {
	for _, root := range declaredRoots {
		if filepath.Clean(root) == filepath.Clean(s.root) {
			continue
		}
		if s.declaredRootSelectorFromRoots(root, declaredRoots) == selector {
			return root, true
		}
	}
	return "", false
}

func workspaceSourceHash(root string) (string, error) {
	var entries []string
	buffer := make([]byte, 256*1024)
	fileHash := sha256.New()
	var digest [sha256.Size]byte
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(path), ".lua") {
			file, readErr := os.Open(path)
			if readErr != nil {
				return readErr
			}
			fileHash.Reset()
			for {
				n, readErr := file.Read(buffer)
				if n > 0 {
					_, _ = fileHash.Write(buffer[:n])
				}
				if readErr == io.EOF {
					break
				}
				if readErr != nil {
					_ = file.Close()
					return readErr
				}
			}
			_ = file.Close()
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			entries = append(entries, filepath.ToSlash(rel)+"\x00"+hex.EncodeToString(fileHash.Sum(digest[:0])))
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(entries)
	return sourceHash([]byte(strings.Join(entries, "\n"))), nil
}

func (s *server) summary() (map[string]any, error) {
	s.workspaceMu.RLock()
	defer s.workspaceMu.RUnlock()
	documents := make([]string, 0, len(s.workspace.Documents))
	for uri := range s.workspace.Documents {
		documents = append(documents, uri)
	}
	sort.Strings(documents)
	resources := make([]map[string]any, 0)
	if graph := s.workspace.FiveMResourceGraph; graph != nil {
		for name, node := range graph.ByName {
			if node == nil || node.Resource == nil {
				continue
			}
			resources = append(resources, map[string]any{"name": name, "root": node.RootURI, "dependencies": node.Dependencies, "provides": node.Provides, "clientExports": node.Resource.ClientExports, "serverExports": node.Resource.ServerExports})
		}
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i]["name"].(string) < resources[j]["name"].(string) })
	return map[string]any{"root": s.root, "documents": documents, "resources": resources}, nil
}

func (s *server) validateAdvancedParams(params map[string]any) error {
	var validate func(any) error
	validate = func(value any) error {
		switch value := value.(type) {
		case map[string]any:
			for key, nested := range value {
				if text, ok := nested.(string); ok {
					switch key {
					case "path":
						if _, err := s.safePath(text); err != nil {
							return fmt.Errorf("unsafe path parameter: %w", err)
						}
					case "uri":
						if err := s.validateAdvancedURI(text); err != nil {
							return err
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
	return validate(params)
}

func (s *server) validateAdvancedURI(value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "file" || parsed.Host != "" {
		return fmt.Errorf("path-bearing URI must be a local file in the workspace")
	}
	path := filepath.FromSlash(parsed.Path)
	if len(path) >= 3 && path[0] == filepath.Separator && path[2] == ':' {
		path = path[1:]
	}
	if _, err := s.confinedPath(path); err != nil {
		return err
	}
	return nil
}

func (s *server) safePath(name string) (string, error) {
	if filepath.IsAbs(name) || strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("path must be a non-empty workspace-relative path")
	}
	return s.confinedPath(filepath.Join(s.root, filepath.Clean(name)))
}

// readPath permits explicitly declared secondary roots using @folder/path.
// Mutating operations continue to use safePath and remain primary-root only.
func (s *server) readPath(name string) (string, error) {
	if strings.HasPrefix(name, "@") {
		parts := strings.SplitN(filepath.FromSlash(strings.TrimPrefix(filepath.ToSlash(name), "@")), string(filepath.Separator), 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", fmt.Errorf("declared-root path must use @folder/path")
		}
		root, found := s.declaredRootForSelector(parts[0])
		if !found {
			return "", fmt.Errorf("path does not name a declared workspace folder")
		}
		return confinedToRoot(root, filepath.Join(root, parts[1]))
	}
	return s.safePath(name)
}

func confinedToRoot(root, target string) (string, error) {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("cannot resolve workspace root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", fmt.Errorf("cannot resolve path in workspace: %w", err)
	}
	resolvedRoot, _ = filepath.Abs(resolvedRoot)
	resolved, _ = filepath.Abs(resolved)
	rel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workspace root")
	}
	return resolved, nil
}

// confinedPath resolves both the workspace root and target before comparing
// them. Lexical checks alone permit a workspace symlink to point outside it.
func (s *server) confinedPath(path string) (string, error) {
	root, err := filepath.EvalSymlinks(s.root)
	if err != nil {
		return "", fmt.Errorf("cannot resolve workspace root: %w", err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("cannot resolve workspace root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("cannot resolve path in workspace: %w", err)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf("cannot resolve path in workspace: %w", err)
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workspace root")
	}
	return resolved, nil
}

// validateEdits is deliberately read-only. It validates and applies proposed
// edits to an in-memory copy solely to produce a preview; callers must apply
// the returned edit themselves after any required confirmation.
func (s *server) validateEdits(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s.workspaceMu.RLock()
	defer s.workspaceMu.RUnlock()
	var args workspaceEditArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	files := append([]workspaceFileEdits(nil), args.Edits...)
	for path, edits := range args.Changes {
		version, hasVersion := args.SourceVersions[path]
		var sourceVersion *int
		if hasVersion {
			sourceVersion = &version
		}
		files = append(files, workspaceFileEdits{Path: path, Edits: edits, SourceHash: args.SourceHashes[path], Version: sourceVersion})
	}
	result := map[string]any{"valid": true, "files": []any{}, "errors": []string{}}
	fileResults := result["files"].([]any)
	errorsFound := result["errors"].([]string)
	if len(files) == 0 {
		errorsFound = append(errorsFound, "at least one edit is required")
	}
	seen := map[string]bool{}
	for _, file := range files {
		entry := map[string]any{"path": file.Path, "valid": false}
		fileResults = append(fileResults, entry)
		if err := s.rejectSymlinkMutationPath(file.Path); err != nil {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: %v", file.Path, err))
			continue
		}
		path, err := s.safePath(file.Path)
		if err != nil {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: %v", file.Path, err))
			continue
		}
		if seen[path] {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: duplicate edit target", file.Path))
			continue
		}
		seen[path] = true
		key := filepath.ToSlash(filepath.Clean(path))
		version, open := s.overlayState().versions[key]
		var source []byte
		if open {
			if file.Version == nil || *file.Version != version {
				errorsFound = append(errorsFound, fmt.Sprintf("%s: open buffer version mismatch", file.Path))
				continue
			}
			doc := s.workspace.Documents[s.workspace.MCPDocumentURI(path)]
			if doc == nil || doc.Tree == nil {
				errorsFound = append(errorsFound, fmt.Sprintf("%s: open buffer is not indexed", file.Path))
				continue
			}
			source = doc.Source()
		} else {
			info, statErr := os.Stat(path)
			if statErr != nil {
				errorsFound = append(errorsFound, fmt.Sprintf("%s: %v", file.Path, statErr))
				continue
			}
			if !info.Mode().IsRegular() {
				errorsFound = append(errorsFound, fmt.Sprintf("%s: edit target must be a regular file", file.Path))
				continue
			}
			source, err = os.ReadFile(path)
			if err != nil {
				errorsFound = append(errorsFound, fmt.Sprintf("%s: %v", file.Path, err))
				continue
			}
		}
		hash := sourceHash(source)
		entry["sourceHash"] = hash
		expected := file.SourceHash
		if expected == "" {
			expected = file.ExpectedHash
		}
		if expected == "" {
			expected = file.Hash
		}
		if expected == "" {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: source hash is required for preview", file.Path))
			continue
		}
		if expected != hash {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: source is stale (expected hash %s, current hash %s)", file.Path, expected, hash))
			continue
		}
		positions := make([]lsp.Position, 0, len(file.Edits)*2)
		for _, edit := range file.Edits {
			positions = append(positions, edit.Range.Start, edit.Range.End)
		}
		offsets, err := sourceOffsets(source, positions)
		if err != nil {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: invalid edit range: %v", file.Path, err))
			continue
		}
		located := make([]locatedEdit, 0, len(file.Edits))
		for i, edit := range file.Edits {
			start, end := offsets[i*2], offsets[i*2+1]
			if end < start {
				errorsFound = append(errorsFound, fmt.Sprintf("%s: edit range ends before it starts", file.Path))
				located = nil
				break
			}
			located = append(located, locatedEdit{newText: edit.NewText, start: start, end: end, index: i})
		}
		if located == nil {
			continue
		}
		sort.Slice(located, func(i, j int) bool {
			if located[i].start != located[j].start {
				return located[i].start < located[j].start
			}
			return located[i].index < located[j].index
		})
		for i := 1; i < len(located); i++ {
			if located[i].start < located[i-1].end {
				errorsFound = append(errorsFound, fmt.Sprintf("%s: overlapping edits", file.Path))
				located = nil
				break
			}
		}
		if located == nil {
			continue
		}
		preview := renderEdits(source, located)
		entry["valid"] = true
		entry["preview"] = string(preview)
		entry["editCount"] = len(located)
	}
	result["files"] = fileResults
	result["errors"] = errorsFound
	result["valid"] = len(errorsFound) == 0
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}

func sourceHash(source []byte) string {
	hash := sha256.Sum256(source)
	return hex.EncodeToString(hash[:])
}

func sourceOffsets(source []byte, positions []lsp.Position) ([]int, error) {
	lineStarts := []int{0}
	for offset, b := range source {
		if b == '\n' {
			lineStarts = append(lineStarts, offset+1)
		}
	}
	type requestedOffset struct {
		position lsp.Position
		index    int
	}
	requested := make([]requestedOffset, len(positions))
	for i, position := range positions {
		if int(position.Line) >= len(lineStarts) {
			return nil, fmt.Errorf("line %d is outside source", position.Line)
		}
		requested[i] = requestedOffset{position: position, index: i}
	}
	sort.Slice(requested, func(i, j int) bool {
		if requested[i].position.Line != requested[j].position.Line {
			return requested[i].position.Line < requested[j].position.Line
		}
		return requested[i].position.Character < requested[j].position.Character
	})
	offsets := make([]int, len(positions))
	line := uint32(^uint32(0))
	offset := 0
	units := uint32(0)
	for _, request := range requested {
		if request.position.Line != line {
			line = request.position.Line
			offset = lineStarts[line]
			units = 0
		}
		for offset < len(source) && source[offset] != '\n' && units < request.position.Character {
			runeValue, size := utf8.DecodeRune(source[offset:])
			if runeValue == utf8.RuneError && size == 1 {
				return nil, fmt.Errorf("invalid UTF-8 source")
			}
			units++
			if runeValue > 0xffff {
				units++
			}
			offset += size
		}
		if units != request.position.Character {
			return nil, fmt.Errorf("character %d is outside line %d", request.position.Character, request.position.Line)
		}
		offsets[request.index] = offset
	}
	return offsets, nil
}

func renderEdits(source []byte, edits []locatedEdit) []byte {
	size := len(source)
	for _, edit := range edits {
		size += len(edit.newText) - (edit.end - edit.start)
	}
	preview := make([]byte, 0, size)
	last := 0
	for _, edit := range edits {
		preview = append(preview, source[last:edit.start]...)
		preview = append(preview, edit.newText...)
		last = edit.end
	}
	return append(preview, source[last:]...)
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// structuredResult keeps the existing text block for clients that only support
// TextContent while also exposing JSON objects through MCP's structured output
// field. MCP 2025-06 and pi's client schema require structuredContent to be an
// object, so array and scalar results remain available through the text block.
func structuredResult(text string) *mcp.CallToolResult {
	result := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	var value any
	if err := json.Unmarshal([]byte(text), &value); err == nil {
		if _, ok := value.(map[string]any); ok {
			result.StructuredContent = json.RawMessage(text)
		}
	}
	return result
}
