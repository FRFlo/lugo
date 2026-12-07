package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coalaura/plain"

	"github.com/FRFlo/lugo/ast"
	"github.com/FRFlo/lugo/parser"
)

const (
	MaxWorkspaceResults    = 100
	DefaultMaxFileSize     = 4 * 1024 * 1024
	DefaultMaxParserErrors = 50
)

type Server struct {
	// Identity
	Version               string
	RootURI               string
	lowerRootPath         string
	WorkspaceFolders      []string
	lowerWorkspaceFolders []string

	// Config
	LibraryPaths              []string
	mcpOptions                InitializationOptions
	FiveMServerConfig         string
	lowerLibraryPaths         []string
	IgnoreGlobs               []string
	compiledIgnores           []IgnorePattern
	BannedSymbols             map[string]string
	MaxParseErrors            int
	MaxFileSize               int64
	locale                    string
	positionEncoding          string
	snippetSupport            bool
	hoverMarkdownSupport      bool
	completionMarkdownSupport bool
	codeActionLiteralSupport  bool
	codeActionDataSupport     bool
	codeActionResolveEdit     bool
	codeActionPreferred       bool
	codeActionKindValueSet    []string
	codeActionKindFilter      bool
	workspaceFolderSupport    bool
	workDoneProgressSupport   bool
	canceledRequests          map[string]struct{}
	canceledRequestsMu        sync.Mutex
	shutdownReceived          bool
	initializeReceived        bool
	initializedReceived       bool
	mcpMu                     sync.Mutex
	mcpWorkspace              bool
	trace                     TraceContext

	// Transport & Logging
	Reader *bufio.Reader
	Writer io.Writer
	Log    *plain.Plain

	// Workspace State
	Documents                  map[string]*Document
	metatableIndexMu           sync.Mutex
	metatableIndexVersion      uint64
	fiveMEventIndex            fiveMEventIndex
	newIndexWrites             *newIndexWriteIndex
	metatableTypeDependents    map[string]map[string]struct{}
	metatableInvalidationBatch map[string]struct{}
	OpenFiles                  map[string]bool
	documentVersions           map[string]int
	ignoredOpenSources         map[string][]byte
	oversizedOpenFiles         map[string]bool
	activeURIs                 map[string]bool
	visitedDirs                map[string]bool
	workspaceReadDir           func(string) ([]os.DirEntry, error)
	workspaceStat              func(string) (fs.FileInfo, error)
	FiveMResourceGraph         *FiveMResourceGraph
	fiveMConfigPublished       map[string]struct{}
	uriCache                   map[string]string
	symlinkCache               map[string]string

	// Global Index
	GlobalIndex       *GlobalIndex
	TableAliases      map[uint64]uint64            // class hash → table receiver hash (from @type annotations)
	TableAliasSources map[uint64]map[string]uint64 // class hash → source URI → table receiver hash
	KnownGlobals      map[string]bool
	KnownGlobalGlobs  []string
	FrameworkAdapters []FrameworkAdapter

	// Feature Toggles
	IsIndexing               bool
	DiagUndefinedGlobals     bool
	DiagImplicitGlobals      bool
	DiagUnusedLocal          bool
	DiagUnusedFunction       bool
	DiagUnusedParameter      bool
	DiagUnusedLoopVar        bool
	DiagShadowing            bool
	DiagUnreachableCode      bool
	DiagAmbiguousReturns     bool
	DiagDeprecated           bool
	DiagDuplicateField       bool
	DiagUnbalancedAssignment bool
	DiagDuplicateLocal       bool
	DiagSelfAssignment       bool
	DiagEmptyBlock           bool
	DiagFormatString         bool
	DiagTypeCheck            bool
	DiagRedundantParameter   bool
	DiagRedundantValue       bool
	DiagRedundantReturn      bool
	DiagLoopVarMutation      bool
	DiagIncorrectVararg      bool
	DiagShadowingLoopVar     bool
	DiagConstantCondition    bool
	DiagUnreachableElse      bool
	DiagUsedIgnoredVar       bool

	InlayParamHints    bool
	InlaySuppressMatch bool
	InlayImplicitSelf  bool

	FeatureDocHighlight   bool
	FeatureHoverEval      bool
	FeatureCodeLens       bool
	FeatureFormatting     bool
	FormatOpinionated     bool
	SuggestFunctionParams bool
	FeatureFormatAlerts   bool

	// FiveM-specific Fields
	DiagFiveMUnaccountedFile      bool
	DiagFiveMUnknownExport        bool
	DiagFiveMUnknownResource      bool
	DiagFiveMEventDirection       bool
	DiagFiveMEventPayload         bool
	DiagFiveMServerConfig         bool
	DiagFiveMUnregisteredNetEvent bool
	DiagFiveMUnknownEvent         bool
	DiagFiveMTrustBoundary        bool
	DiagFiveMPerformance          bool
	DiagFiveMSQL                  bool
	SQLAdapters                   []FiveMSQLAdapterMetadata

	// CI Fields
	IsCI              bool
	CIDiagnosticCount int
	CIErrorCount      int

	// Shared Buffers
	sharedParser     *parser.Parser
	diagBuf          []Diagnostic
	semTokensBuf     []SemanticToken
	semDataBuf       []uint32
	actualReadsBuf   []int
	depCache         map[ast.NodeID]DepInfo
	seenKeysBuf      map[uint64]ast.NodeID
	unusedDefsBuf    []bool
	deadStoresBuf    map[ast.NodeID]*DeadStoreInfo
	suggestCache     map[string]string
	visibilityCache  map[*Document]bool
	sharedCommentBuf []byte
	sharedDepBuf     []byte
}

const (
	maxReusableBufferCapacity = 64 * 1024
	maxReusableParserCapacity = 16 * 1024
	maxReusableASTCapacity    = 64 * 1024
)

func trimReusableSlice[T any](buf []T, maxCap int) []T {
	if cap(buf) > maxCap {
		return nil
	}
	return buf[:0]
}

// trimSharedBuffers releases request-local backing arrays that grew well beyond
// normal requests, while retaining ordinary capacities for allocation-free reuse.
func (s *Server) trimSharedBuffers() {
	if s == nil {
		return
	}
	s.diagBuf = trimReusableSlice(s.diagBuf, maxReusableBufferCapacity)
	s.semTokensBuf = trimReusableSlice(s.semTokensBuf, maxReusableBufferCapacity)
	s.semDataBuf = trimReusableSlice(s.semDataBuf, maxReusableBufferCapacity)
	s.actualReadsBuf = trimReusableSlice(s.actualReadsBuf, maxReusableBufferCapacity)
	s.sharedCommentBuf = trimReusableSlice(s.sharedCommentBuf, maxReusableBufferCapacity)
	s.sharedDepBuf = trimReusableSlice(s.sharedDepBuf, maxReusableBufferCapacity)
	if s.sharedParser != nil {
		s.sharedParser.TrimOversized(maxReusableParserCapacity)
	}
}

// evictClosedDocumentCaches drops memory-heavy caches for documents that are closed
// or not currently opened. This keeps AST + Resolver in memory for cross-document
// features while freeing large in-memory caches tied to the source bytes.
//
// Rules:
//   - Do not touch Resolver or Tree (AST remains required for cross-document features)
//   - Preserve library document source/caches so std/runtime hover and signature metadata
//     remain available after unrelated workspace files are closed/reopened.
//   - For each non-library document not currently open (OpenFiles[uri] is false/absent):
//   - clear TypeCache, Inferring, LuaDocCache; retain ActualReads and MutatedLocals
//   - preserve Tree.Source because the retained AST and Resolver still depend on it
func evictClosedDocumentCaches(s *Server) {
	if s == nil {
		return
	}
	for uri, doc := range s.Documents {
		if doc == nil {
			continue
		}
		if doc.IsLibrary {
			continue
		}
		// Skip currently open documents
		if s.OpenFiles != nil {
			if open, ok := s.OpenFiles[uri]; ok && open {
				continue
			}
		}

		// Evict large caches. Preserve AST (doc.Tree) and Resolver for cross-doc features.
		doc.TypeCache.Drop()
		doc.Inferring = nil
		doc.LuaDocCache = nil
		doc.invalidateMetatableAttachmentIndex()
		// Keep Tree.Source because the retained AST and Resolver depend on source offsets.
		if doc.Tree != nil {
			doc.cacheEvictedMetatableNodeText()
			doc.Tree.TrimOversized(maxReusableASTCapacity)
		}
		if doc.Resolver != nil {
			doc.Resolver.TrimOversized(maxReusableASTCapacity)
		}
	}
}

func NewServer(version string) *Server {
	return &Server{
		Version: version,
		Reader:  bufio.NewReader(os.Stdin),
		Writer:  os.Stdout,

		// Workspace State
		Documents:          make(map[string]*Document),
		OpenFiles:          make(map[string]bool),
		documentVersions:   make(map[string]int),
		IsIndexing:         true,
		FiveMResourceGraph: NewFiveMResourceGraph(),
		uriCache:           make(map[string]string, 1024),

		// Global Index
		GlobalIndex:       NewGlobalIndex(),
		TableAliases:      make(map[uint64]uint64),
		TableAliasSources: make(map[uint64]map[string]uint64),

		// Shared Buffers
		sharedParser:     parser.New(nil, ast.NewTree(nil), 50),
		diagBuf:          make([]Diagnostic, 0, 1024),
		semTokensBuf:     make([]SemanticToken, 0, 4096),
		semDataBuf:       make([]uint32, 0, 4096*5),
		actualReadsBuf:   make([]int, 0, 4096),
		sharedCommentBuf: make([]byte, 0, 1024),
		sharedDepBuf:     make([]byte, 0, 128),

		// Configuration Defaults
		MaxParseErrors:            DefaultMaxParserErrors,
		MaxFileSize:               DefaultMaxFileSize,
		positionEncoding:          "utf-16",
		snippetSupport:            true,
		hoverMarkdownSupport:      true,
		completionMarkdownSupport: true,
		codeActionLiteralSupport:  true,
		codeActionDataSupport:     true,
		codeActionResolveEdit:     true,
		codeActionPreferred:       true,
		canceledRequests:          make(map[string]struct{}),
	}
}

func (s *Server) Start() error {
	s.Log = plain.New(
		plain.WithTarget(os.Stderr),
		plain.WithDate(plain.RFC3339Local),
	)

	s.Log.Printf(s.message("log.server.started"), s.Version)
	RecordTelemetry(WithTraceContext(context.Background(), s.trace), "lugo.lsp.lifecycle", map[string]any{"state": "started", "version": s.Version})
	defer RecordTelemetry(WithTraceContext(context.Background(), s.trace), "lugo.lsp.lifecycle", map[string]any{"state": "stopped"})

	for {
		msg, err := readMessage(s.Reader, s.locale)
		if err != nil {
			if err == io.EOF || strings.Contains(err.Error(), "closed") {
				s.Log.Println(s.message("log.server.input-closed"))
				RecordTelemetry(WithTraceContext(context.Background(), s.trace), "lugo.lsp.transport", map[string]any{"operation": "read", "status": "closed"})

				break
			}

			s.Log.Errorf(s.message("log.server.read-error"), err)
			RecordTelemetry(WithTraceContext(context.Background(), s.trace), "lugo.lsp.transport", map[string]any{"operation": "read", "status": "error", "error_type": fmt.Sprintf("%T", err)})

			continue
		}

		var req Request

		err = json.Unmarshal(msg, &req)
		if err != nil {
			s.Log.Errorf(s.message("log.server.decode-error"), err)
			RecordTelemetry(WithTraceContext(context.Background(), s.trace), "lugo.lsp.request", map[string]any{"status": "parse_error", "error_type": fmt.Sprintf("%T", err)})
			_ = writeProtocolResponse(WithTraceContext(context.Background(), s.trace), s.Writer, "parse", Response{
				RPC: "2.0",
				ID:  nil,
				Error: ResponseError{
					Code:    -32700,
					Message: s.message("rpc.parse"),
				},
			})

			continue
		}
		// Responses to server-originated requests have no method. They must not
		// be answered: their IDs can coincide with client request IDs.
		if req.RPC == "2.0" && req.Method == "" {
			var response struct {
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if json.Unmarshal(msg, &response) == nil && (response.Result != nil || response.Error != nil) {
				continue
			}
		}
		if req.RPC != "2.0" || req.Method == "" {
			RecordTelemetry(WithTraceContext(context.Background(), s.trace), "lugo.lsp.request", map[string]any{"status": "invalid"})
			if req.ID != nil {
				_ = writeProtocolResponse(WithTraceContext(context.Background(), s.trace), s.Writer, "invalid", Response{
					RPC: "2.0",
					ID:  req.ID,
					Error: ResponseError{
						Code:    -32600,
						Message: s.message("rpc.invalid-request"),
					},
				})
			}
			continue
		}

		if req.Method != "$/cancelRequest" && req.ID != nil && s.takeCanceledRequest(req.ID) {
			RecordTelemetry(WithTraceContext(context.Background(), s.trace), "lugo.lsp.request", map[string]any{"method": req.Method, "status": "cancelled"})
			_ = writeProtocolResponse(WithTraceContext(context.Background(), s.trace), s.Writer, "cancel", Response{
				RPC: "2.0",
				ID:  req.ID,
				Error: ResponseError{
					Code:    -32800,
					Message: s.message("rpc.cancelled"),
				},
			})
			continue
		}

		s.handleMessage(req)
	}

	return nil
}

func (s *Server) applyInitializationOptions(opts InitializationOptions) (needsReindex bool, needsRepublish bool) {
	SetTelemetryEnabled(opts.TelemetryEnabled)
	if s.FiveMServerConfig != opts.FiveMServerConfig {
		s.FiveMServerConfig = opts.FiveMServerConfig
		s.invalidateFiveMEventConfiguration()
		needsRepublish = true
	}
	if opts.TelemetryTraceID != "" {
		s.trace = TraceContext{TraceID: opts.TelemetryTraceID, SpanID: opts.TelemetrySpanID}
	}

	effectiveLibraryPaths := s.buildConfiguredLibraryPaths(opts.LibraryPaths)
	if s.setLibraryPaths(effectiveLibraryPaths) {
		needsReindex = true
	}

	if s.setIgnoreGlobs(opts.IgnoreGlobs) {
		needsReindex = true
	}

	selectedAdapters := selectFrameworkAdapters(opts.FrameworkAdapters)
	adapterGlobals := make([]string, 0)
	for _, adapter := range selectedAdapters {
		adapterGlobals = append(adapterGlobals, adapter.KnownGlobals...)
	}
	knownGlobals := append(slices.Clone(opts.KnownGlobals), adapterGlobals...)
	if s.setKnownGlobals(knownGlobals) {
		needsRepublish = true
	}
	if !frameworkAdaptersEqual(s.FrameworkAdapters, selectedAdapters) {
		s.FrameworkAdapters = selectedAdapters
		needsRepublish = true
	}

	if !maps.Equal(s.BannedSymbols, opts.BannedSymbols) {
		s.BannedSymbols = opts.BannedSymbols

		needsRepublish = true
	}

	setCfg(&s.MaxParseErrors, opts.ParserMaxErrors, &needsRepublish)

	maxSize := int64(opts.MaxFileSizeMB) * 1024 * 1024

	if maxSize <= 0 {
		maxSize = DefaultMaxFileSize
	}

	setCfg(&s.MaxFileSize, maxSize, &needsReindex)

	setCfg(&s.DiagUndefinedGlobals, opts.DiagUndefinedGlobals, &needsRepublish)
	setCfg(&s.DiagImplicitGlobals, opts.DiagImplicitGlobals, &needsRepublish)
	setCfg(&s.DiagUnusedLocal, opts.DiagUnusedLocal, &needsRepublish)
	setCfg(&s.DiagUnusedFunction, opts.DiagUnusedFunction, &needsRepublish)
	setCfg(&s.DiagUnusedParameter, opts.DiagUnusedParameter, &needsRepublish)
	setCfg(&s.DiagUnusedLoopVar, opts.DiagUnusedLoopVar, &needsRepublish)
	setCfg(&s.DiagShadowing, opts.DiagShadowing, &needsRepublish)
	setCfg(&s.DiagUnreachableCode, opts.DiagUnreachableCode, &needsRepublish)
	setCfg(&s.DiagAmbiguousReturns, opts.DiagAmbiguousReturns, &needsRepublish)
	setCfg(&s.DiagDeprecated, opts.DiagDeprecated, &needsRepublish)
	setCfg(&s.DiagDuplicateField, opts.DiagDuplicateField, &needsRepublish)
	setCfg(&s.DiagUnbalancedAssignment, opts.DiagUnbalancedAssignment, &needsRepublish)
	setCfg(&s.DiagDuplicateLocal, opts.DiagDuplicateLocal, &needsRepublish)
	setCfg(&s.DiagSelfAssignment, opts.DiagSelfAssignment, &needsRepublish)
	setCfg(&s.DiagEmptyBlock, opts.DiagEmptyBlock, &needsRepublish)
	setCfg(&s.DiagFormatString, opts.DiagFormatString, &needsRepublish)
	setCfg(&s.DiagTypeCheck, opts.DiagTypeCheck, &needsRepublish)
	setCfg(&s.DiagRedundantParameter, opts.DiagRedundantParameter, &needsRepublish)
	setCfg(&s.DiagRedundantValue, opts.DiagRedundantValue, &needsRepublish)
	setCfg(&s.DiagRedundantReturn, opts.DiagRedundantReturn, &needsRepublish)
	setCfg(&s.DiagLoopVarMutation, opts.DiagLoopVarMutation, &needsRepublish)
	setCfg(&s.DiagIncorrectVararg, opts.DiagIncorrectVararg, &needsRepublish)
	setCfg(&s.DiagShadowingLoopVar, opts.DiagShadowingLoopVar, &needsRepublish)
	setCfg(&s.DiagConstantCondition, opts.DiagConstantCondition, &needsRepublish)
	setCfg(&s.DiagUnreachableElse, opts.DiagUnreachableElse, &needsRepublish)
	setCfg(&s.DiagUsedIgnoredVar, opts.DiagUsedIgnoredVar, &needsRepublish)

	setCfg(&s.InlayParamHints, opts.InlayParamHints, nil)
	setCfg(&s.InlaySuppressMatch, opts.InlaySuppressMatch, nil)
	setCfg(&s.InlayImplicitSelf, opts.InlayImplicitSelf, nil)

	setCfg(&s.FeatureDocHighlight, opts.FeatureDocHighlight, nil)
	setCfg(&s.FeatureHoverEval, opts.FeatureHoverEval, nil)
	setCfg(&s.FeatureCodeLens, opts.FeatureCodeLens, nil)
	setCfg(&s.FeatureFormatting, opts.FeatureFormatting, nil)
	setCfg(&s.FormatOpinionated, opts.FormatOpinionated, nil)
	setCfg(&s.SuggestFunctionParams, opts.SuggestFunctionParams, nil)
	setCfg(&s.FeatureFormatAlerts, opts.FeatureFormatAlerts, nil)

	setCfg(&s.DiagFiveMUnaccountedFile, opts.DiagFiveMUnaccountedFile, &needsRepublish)
	setCfg(&s.DiagFiveMUnknownExport, opts.DiagFiveMUnknownExport, &needsRepublish)
	setCfg(&s.DiagFiveMUnknownResource, opts.DiagFiveMUnknownResource, &needsRepublish)
	setCfg(&s.DiagFiveMEventDirection, opts.DiagFiveMEventDirection, &needsRepublish)
	setCfg(&s.DiagFiveMEventPayload, opts.DiagFiveMEventPayload, &needsRepublish)
	setCfg(&s.DiagFiveMServerConfig, opts.DiagFiveMServerConfig, &needsRepublish)
	setCfg(&s.DiagFiveMUnregisteredNetEvent, opts.DiagFiveMUnregisteredNetEvent, &needsRepublish)
	setCfg(&s.DiagFiveMUnknownEvent, opts.DiagFiveMUnknownEvent, &needsRepublish)
	setCfg(&s.DiagFiveMTrustBoundary, opts.DiagFiveMTrustBoundary, &needsRepublish)
	setCfg(&s.DiagFiveMPerformance, opts.DiagFiveMPerformance, &needsRepublish)
	setCfg(&s.DiagFiveMSQL, opts.DiagFiveMSQL, &needsRepublish)
	if !slices.EqualFunc(s.SQLAdapters, opts.SQLAdapters, func(a, b FiveMSQLAdapterMetadata) bool {
		return a.Name == b.Name && slices.Equal(a.Calls, b.Calls) && slices.Equal(a.SyncCalls, b.SyncCalls)
	}) {
		s.SQLAdapters = append(s.SQLAdapters[:0], opts.SQLAdapters...)
		needsRepublish = true
	}

	return needsReindex, needsRepublish
}

func (s *Server) setIgnoreGlobs(globs []string) bool {
	oldPatterns := make(map[IgnorePattern]struct{}, len(s.compiledIgnores))
	for _, pattern := range s.compiledIgnores {
		oldPatterns[pattern] = struct{}{}
	}
	next := Server{IgnoreGlobs: globs}
	next.compileIgnorePatterns()
	newPatterns := make(map[IgnorePattern]struct{}, len(next.compiledIgnores))
	for _, pattern := range next.compiledIgnores {
		newPatterns[pattern] = struct{}{}
	}
	s.IgnoreGlobs = slices.Clone(globs)
	if maps.Equal(oldPatterns, newPatterns) {
		return false
	}

	s.compiledIgnores = next.compiledIgnores

	return true
}

func (s *Server) buildConfiguredLibraryPaths(paths []string) []string {
	configured := slices.Clone(paths)

	return configured
}

func (s *Server) setKnownGlobals(globals []string) bool {
	var (
		newKnownGlobals     map[string]bool
		newKnownGlobalGlobs []string
	)

	if len(globals) > 0 {
		newKnownGlobals = make(map[string]bool, len(globals))
		newKnownGlobalGlobs = make([]string, 0, len(globals))

		for _, g := range globals {
			if strings.ContainsAny(g, "*?") {
				newKnownGlobalGlobs = append(newKnownGlobalGlobs, g)
			} else {
				newKnownGlobals[g] = true
			}
		}
		slices.Sort(newKnownGlobalGlobs)
		newKnownGlobalGlobs = slices.Compact(newKnownGlobalGlobs)
	}

	if maps.Equal(s.KnownGlobals, newKnownGlobals) && slices.Equal(s.KnownGlobalGlobs, newKnownGlobalGlobs) {
		return false
	}

	s.KnownGlobals = newKnownGlobals
	s.KnownGlobalGlobs = newKnownGlobalGlobs

	return true
}

func (s *Server) setLibraryPaths(paths []string) bool {
	resolved := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, lib := range paths {
		if realPath, err := filepath.EvalSymlinks(lib); err == nil {
			lib = realPath
		}
		if _, ok := seen[lib]; ok {
			continue
		}
		seen[lib] = struct{}{}
		resolved = append(resolved, lib)
	}
	if slices.Equal(s.LibraryPaths, resolved) {
		return false
	}

	s.LibraryPaths = resolved
	s.lowerLibraryPaths = s.lowerLibraryPaths[:0]

	for _, lib := range s.LibraryPaths {
		s.lowerLibraryPaths = append(s.lowerLibraryPaths, strings.ToLower(filepath.Clean(filepath.FromSlash(lib))))
	}

	return true
}

type recoverableMCPRequestContextKey struct{}

func withRecoverableMCPRequest(ctx context.Context) context.Context {
	return context.WithValue(ctx, recoverableMCPRequestContextKey{}, true)
}

func isRecoverableMCPRequest(ctx context.Context) bool {
	recoverable, _ := ctx.Value(recoverableMCPRequestContextKey{}).(bool)
	return recoverable
}

func mcpMethodClass(method string) string {
	switch {
	case strings.HasPrefix(method, "textDocument/"):
		return "text_document"
	case strings.HasPrefix(method, "workspace/"):
		return "workspace"
	case strings.HasPrefix(method, "lugo/"):
		return "lugo"
	case strings.HasPrefix(method, "$/"):
		return "protocol"
	default:
		return "other"
	}
}

func (s *Server) handleMessage(req Request) {
	s.handleMessageContext(WithTraceContext(context.Background(), s.trace), req)
}

func (s *Server) handleMessageContext(parent context.Context, req Request) {
	ctx, _ := StartSpan(parent)
	started := time.Now()
	RecordTelemetry(ctx, "lugo.lsp.request.start", map[string]any{"method": req.Method, "has_id": req.ID != nil})
	status := "ok"
	defer func() {
		RecordTelemetry(ctx, "lugo.lsp.request.finish", map[string]any{"method": req.Method, "status": status, "duration_ms": time.Since(started).Milliseconds()})
	}()
	defer s.trimSharedBuffers()
	defer func() {
		if r := recover(); r != nil {
			status = "panic"
			if isRecoverableMCPRequest(parent) {
				RecordTelemetry(ctx, "lsp_request_panic_recovered", map[string]any{
					"boundary":     "embedded_mcp",
					"method_class": mcpMethodClass(req.Method),
					"panic_type":   fmt.Sprintf("%T", r),
				})
				if req.ID != nil {
					_ = writeProtocolResponse(ctx, s.Writer, "panic", Response{
						RPC: "2.0",
						ID:  req.ID,
						Error: ResponseError{
							Code:    -32603,
							Message: s.message("rpc.internal"),
						},
					})
				}
				return
			}

			// Do not expose panic values or raw stack paths on the protocol/log
			// channel. The bounded crash envelope retains a redacted stack locally.
			s.Log.Errorf(s.message("log.server.panic"), mcpMethodClass(req.Method))

			CapturePanicContext(ctx, r, "handleMessage:"+req.Method)
			FlushTelemetry()

			// Attempt to notify the client before we die
			if req.ID != nil {
				writeProtocolResponse(ctx, s.Writer, "panic", Response{
					RPC: "2.0",
					ID:  req.ID,
					Error: ResponseError{
						Code:    -32603, // InternalError
						Message: s.message("rpc.internal"),
					},
				})
			}

			// A panic can leave mutable parser state unsafe. Flush the local journal
			// before fail-fast termination; defer-based cleanup cannot run after Exit.
			os.Exit(1)
		}
	}()

	s.Log.Debugf(s.message("log.server.method"), req.Method)
	if isRecoverableMCPRequest(parent) {
		// Embedded MCP calls use the dispatch helpers directly and have no LSP
		// initialize/initialized handshake.
	} else if req.Method == "initialize" {
		if req.ID == nil {
			return
		}
		if s.initializeReceived {
			s.writeLifecycleError(ctx, req, -32600, s.message("rpc.initialize-once"))
			return
		}
		if !validInitializeParams(req.Params) {
			s.writeLifecycleError(ctx, req, -32602, s.message("rpc.initialize-invalid"))
			return
		}
	} else if req.Method == "exit" {
		// exit is permitted even when initialization never completed.
	} else if !s.initializeReceived {
		if req.ID != nil {
			s.writeLifecycleError(ctx, req, -32002, s.message("rpc.not-initialized"))
		}
		return
	} else if req.Method == "initialized" {
		if s.initializedReceived {
			return
		}
	}

	if s.shutdownReceived && req.Method != "exit" {
		if req.ID != nil {
			_ = writeProtocolResponse(ctx, s.Writer, "shutdown", Response{
				RPC: "2.0",
				ID:  req.ID,
				Error: ResponseError{
					Code:    -32600,
					Message: s.message("rpc.invalid-request"),
				},
			})
		}
		return
	}

	switch req.Method {
	// Lifecycle
	case "initialize":
		s.handleInitialize(req)
		if !isRecoverableMCPRequest(parent) {
			s.initializeReceived = true
		}
	case "initialized":
		s.handleInitialized(req)
		if !isRecoverableMCPRequest(parent) {
			s.initializedReceived = true
		}
	case "shutdown":
		s.handleShutdown(req)
	case "exit":
		s.handleExit()

	// Workspace
	case "workspace/didChangeConfiguration":
		s.handleDidChangeConfiguration(req)
	case "workspace/didChangeWatchedFiles":
		s.handleDidChangeWatchedFiles(req)
	case "workspace/didChangeWorkspaceFolders":
		s.handleDidChangeWorkspaceFolders(req)
	case "workspace/willRenameFiles":
		s.handleWillRenameFiles(req)
	case "$/cancelRequest":
		s.handleCancelRequest(req)
	case "textDocument/didOpen":
		s.handleDidOpen(req)
	case "textDocument/didChange":
		s.handleDidChange(req)
	case "textDocument/didClose":
		s.handleDidClose(req)
	case "lugo/reindex":
		s.handleReindex(req)
	case "lugo/debugExport":
		s.handleDebugExport(req)

	// Symbols & Navigation
	case "textDocument/definition":
		s.handleDefinition(req)
	case "textDocument/typeDefinition":
		s.handleTypeDefinition(req)
	case "textDocument/implementation":
		s.handleImplementation(req)
	case "textDocument/references":
		s.handleReferences(req)
	case "textDocument/documentSymbol":
		s.handleDocumentSymbol(req)
	case "workspace/symbol":
		s.handleWorkspaceSymbol(req)

	// Refactoring & Code Actions
	case "textDocument/codeAction":
		s.handleCodeAction(req)
	case "codeAction/resolve":
		s.handleCodeActionResolve(req)
	case "workspace/executeCommand":
		s.handleExecuteCommand(req)
	case "textDocument/prepareRename":
		s.handlePrepareRename(req)
	case "textDocument/rename":
		s.handleRename(req)
	case "textDocument/linkedEditingRange":
		s.handleLinkedEditingRange(req)

	// Editor Features
	case "textDocument/hover":
		s.handleHover(req)
	case "textDocument/completion":
		s.handleCompletion(req)
	case "textDocument/signatureHelp":
		s.handleSignatureHelp(req)
	case "textDocument/inlayHint":
		s.handleInlayHint(req)
	case "textDocument/documentHighlight":
		s.handleDocumentHighlight(req)
	case "textDocument/semanticTokens/full":
		s.handleSemanticTokensFull(req)
	case "textDocument/formatting":
		s.handleFormatting(req)
	case "textDocument/rangeFormatting":
		s.handleRangeFormatting(req)
	case "textDocument/foldingRange":
		s.handleFoldingRange(req)
	case "textDocument/selectionRange":
		s.handleSelectionRange(req)
	case "textDocument/codeLens":
		s.handleCodeLens(req)
	case "codeLens/resolve":
		s.handleCodeLensResolve(req)
	case "completionItem/resolve":
		s.handleCompletionResolve(req)
	case "inlayHint/resolve":
		s.handleInlayHintResolve(req)
	case "textDocument/semanticTokens/range":
		s.handleSemanticTokensRange(req)
	case "textDocument/documentLink":
		s.handleDocumentLink(req)
	case "documentLink/resolve":
		s.handleDocumentLinkResolve(req)
	case "textDocument/prepareCallHierarchy":
		s.handlePrepareCallHierarchy(req)
	case "callHierarchy/incomingCalls":
		s.handleCallHierarchyIncomingCalls(req)
	case "callHierarchy/outgoingCalls":
		s.handleCallHierarchyOutgoingCalls(req)
	default:
		// JSON-RPC requests must receive a method-not-found response. Ignore
		// unknown notifications, which have no response ID by definition.
		if req.ID != nil {
			_ = writeProtocolResponse(ctx, s.Writer, "unknown", Response{
				RPC: "2.0",
				ID:  req.ID,
				Error: ResponseError{
					Code:    -32601,
					Message: fmt.Sprintf(s.message("rpc.method-not-found"), req.Method),
				},
			})
		}
	}
}

func (s *Server) handleCancelRequest(req Request) {
	var params struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || len(params.ID) == 0 || string(params.ID) == "null" {
		return
	}

	s.canceledRequestsMu.Lock()
	if s.canceledRequests == nil {
		s.canceledRequests = make(map[string]struct{})
	}
	s.canceledRequests[string(params.ID)] = struct{}{}
	s.canceledRequestsMu.Unlock()
}

func (s *Server) takeCanceledRequest(id any) bool {
	key := requestIDBytes(id)
	if len(key) == 0 {
		return false
	}
	s.canceledRequestsMu.Lock()
	defer s.canceledRequestsMu.Unlock()
	_, canceled := s.canceledRequests[string(key)]
	delete(s.canceledRequests, string(key))
	return canceled
}

func requestIDBytes(id any) []byte {
	if raw, ok := id.(json.RawMessage); ok {
		return raw
	}
	encoded, err := json.Marshal(id)
	if err != nil {
		return nil
	}
	return encoded
}

func validInitializeParams(raw json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return false
	}
	for _, key := range []string{"processId", "rootUri", "capabilities"} {
		if len(fields[key]) == 0 {
			return false
		}
	}
	if string(fields["capabilities"]) == "null" {
		return false
	}
	if string(fields["processId"]) != "null" {
		var processID int64
		if json.Unmarshal(fields["processId"], &processID) != nil {
			return false
		}
	}
	var params InitializeParams
	return json.Unmarshal(raw, &params) == nil
}

func (s *Server) writeLifecycleError(ctx context.Context, req Request, code int, message string) {
	if req.ID == nil {
		return
	}
	_ = writeProtocolResponse(ctx, s.Writer, "lifecycle", Response{
		RPC: "2.0",
		ID:  req.ID,
		Error: ResponseError{
			Code:    code,
			Message: message,
		},
	})
}

func (s *Server) handleInitialize(req Request) {
	var params InitializeParams

	err := json.Unmarshal(req.Params, &params)
	if err == nil {
		s.locale = params.Locale
		s.applyClientCapabilities(params.Capabilities)

		if len(params.WorkspaceFolders) > 0 {
			for _, folder := range params.WorkspaceFolders {
				uri := s.normalizeURI(folder.URI)

				s.WorkspaceFolders = append(s.WorkspaceFolders, uri)
				s.lowerWorkspaceFolders = append(s.lowerWorkspaceFolders, strings.ToLower(s.uriToPath(uri)))
			}

			s.RootURI = s.WorkspaceFolders[0]
			s.lowerRootPath = s.lowerWorkspaceFolders[0]
		} else if params.RootURI != "" {
			s.RootURI = s.normalizeURI(params.RootURI)
			s.lowerRootPath = strings.ToLower(s.uriToPath(s.RootURI))

			s.WorkspaceFolders = []string{s.RootURI}
			s.lowerWorkspaceFolders = []string{s.lowerRootPath}
		}

		opts := defaultInitializationOptions()
		if params.InitializationOptions != nil {
			opts = *params.InitializationOptions
		}
		s.applyInitializationOptions(opts)
		if !s.snippetSupport {
			s.SuggestFunctionParams = false
		}
	}

	result := InitializeResult{
		Capabilities: ServerCapabilities{
			TextDocumentSync:   1,
			DefinitionProvider: true,
			HoverProvider:      true,
			RenameProvider: map[string]bool{
				"prepareProvider": true,
			},
			ReferencesProvider:      true,
			DocumentSymbolProvider:  true,
			WorkspaceSymbolProvider: true,
			InlayHintProvider: &InlayHintOptions{
				ResolveProvider: true,
			},
			FoldingRangeProvider:            true,
			SelectionRangeProvider:          true,
			CallHierarchyProvider:           true,
			LinkedEditingRangeProvider:      true,
			DocumentHighlightProvider:       true,
			DocumentFormattingProvider:      true,
			DocumentRangeFormattingProvider: true,
			TypeDefinitionProvider:          true,
			ImplementationProvider:          true,
			PositionEncoding:                s.positionEncoding,
			OffsetEncoding:                  []string{s.positionEncoding},
			WorkDoneProgress:                true,
			CodeActionProvider:              s.codeActionProviderCapability(),
			CodeLensProvider: &CodeLensOptions{
				ResolveProvider: true,
			},
			SignatureHelpProvider: &SignatureHelpOptions{
				TriggerCharacters: []string{"(", ","},
			},
			CompletionProvider: &CompletionOptions{
				TriggerCharacters: []string{".", ":", "\"", "'", "`"},
				ResolveProvider:   true,
			},
			SemanticTokensProvider: &SemanticTokensOptions{
				Legend: SemanticTokensLegend{
					TokenTypes:     []string{"variable", "property", "parameter", "function", "method", "class", "number", "string", "keyword", "regexp"},
					TokenModifiers: []string{"declaration", "readonly", "deprecated", "defaultLibrary"},
				},
				Full:  true,
				Range: true,
			},
			DocumentLinkProvider: &DocumentLinkOptions{
				ResolveProvider: true,
			},
			ExecuteCommandProvider: &ExecuteCommandOptions{
				Commands: []string{"lugo.applySafeFixes"},
			},
			Workspace: &WorkspaceServerCapabilities{
				WorkspaceFolders: &WorkspaceFoldersServerCapabilities{
					Supported:           true,
					ChangeNotifications: true,
				},
				FileOperations: &WorkspaceFileOperationsServerCapabilities{
					WillRename: &FileOperationRegistrationOptions{
						Filters: []FileOperationFilter{
							{
								Scheme: "file",
								Pattern: FileOperationPattern{
									Glob: "**/*.lua",
								},
							},
						},
					},
				},
			},
		},
		ServerInfo: &ServerInfo{
			Name:    "lugo",
			Version: s.Version,
		},
	}

	err = WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: result})
	if err != nil {
		s.Log.Errorf(s.message("log.server.write-error"), err)
	}
}

func (s *Server) applyClientCapabilities(caps *ClientCapabilities) {
	s.positionEncoding = "utf-16"
	s.snippetSupport = true
	s.completionMarkdownSupport = true
	s.codeActionLiteralSupport = false
	s.codeActionDataSupport = false
	s.codeActionResolveEdit = false
	s.codeActionPreferred = false
	s.codeActionKindValueSet = nil
	s.codeActionKindFilter = false
	s.workspaceFolderSupport = false
	s.workDoneProgressSupport = false

	if caps == nil {
		s.applyPositionEncoding()
		return
	}

	if caps.General != nil {
		for _, enc := range caps.General.PositionEncodings {
			if enc == "utf-8" || enc == "utf-16" || enc == "utf-32" {
				s.positionEncoding = enc
				break // honor the client's preference order
			}
		}
	}

	s.snippetSupport = false
	s.hoverMarkdownSupport = false
	s.completionMarkdownSupport = true
	if caps.TextDocument != nil && caps.TextDocument.Completion != nil && caps.TextDocument.Completion.CompletionItem != nil {
		itemCaps := caps.TextDocument.Completion.CompletionItem
		s.snippetSupport = itemCaps.SnippetSupport
		if len(itemCaps.DocumentationFormat) > 0 {
			s.completionMarkdownSupport = false
			for _, format := range itemCaps.DocumentationFormat {
				if format == "markdown" {
					s.completionMarkdownSupport = true
					break
				}
			}
		}
	}
	if caps.TextDocument != nil && caps.TextDocument.Hover != nil {
		for _, format := range caps.TextDocument.Hover.ContentFormat {
			if format == "markdown" {
				s.hoverMarkdownSupport = true
				break
			}
		}
	}
	if caps.TextDocument != nil && caps.TextDocument.CodeAction != nil {
		codeActionCaps := caps.TextDocument.CodeAction
		s.codeActionLiteralSupport = codeActionCaps.CodeActionLiteralSupport != nil
		s.codeActionDataSupport = codeActionCaps.DataSupport
		s.codeActionPreferred = codeActionCaps.IsPreferredSupport
		if codeActionCaps.CodeActionLiteralSupport != nil {
			s.codeActionKindValueSet = slices.Clone(codeActionCaps.CodeActionLiteralSupport.CodeActionKind.ValueSet)
			s.codeActionKindFilter = true
		}
		if codeActionCaps.ResolveSupport != nil {
			for _, property := range codeActionCaps.ResolveSupport.Properties {
				if property == "edit" {
					s.codeActionResolveEdit = true
					break
				}
			}
		}
	}

	if caps.Workspace != nil {
		s.workspaceFolderSupport = caps.Workspace.WorkspaceFolders
	}
	if caps.Window != nil {
		s.workDoneProgressSupport = caps.Window.WorkDoneProgress
	}

	s.applyPositionEncoding()
}

func (s *Server) codeActionProviderCapability() any {
	if !s.codeActionLiteralSupport {
		return nil
	}
	return map[string]any{
		"codeActionKinds": []string{"quickfix", "refactor.rewrite", "source.fixAll"},
		"resolveProvider": s.codeActionDataSupport && s.codeActionResolveEdit,
	}
}

func (s *Server) applyPositionEncoding() {
	for _, doc := range s.Documents {
		if doc != nil && doc.Tree != nil {
			doc.Tree.SetPositionEncoding(s.positionEncoding)
		}
	}
}

func (s *Server) handleInitialized(req Request) {
	_ = req

	s.IsIndexing = false
	// Requests are dispatched on the reader goroutine. Indexing on another
	// goroutine races with didOpen/didChange and shared symbol maps when clients
	// send notifications immediately after initialized. Finish the initial
	// index before dispatching the next request.
	s.refreshWorkspace()
	s.sendShowMessage(3, fmt.Sprintf(s.message("server.ready"), s.Version))
}

func (s *Server) handleDidChangeWorkspaceFolders(req Request) {
	var params DidChangeWorkspaceFoldersParams

	if err := json.Unmarshal(req.Params, &params); err != nil {
		s.Log.Errorf(s.message("log.server.folders-error"), err)

		return
	}
	previousFolders := slices.Clone(s.WorkspaceFolders)

	if len(params.Event.Removed) > 0 {
		removed := make(map[string]bool, len(params.Event.Removed))
		for _, folder := range params.Event.Removed {
			removed[s.normalizeURI(folder.URI)] = true
		}

		workspaceFolders := s.WorkspaceFolders[:0]
		lowerWorkspaceFolders := s.lowerWorkspaceFolders[:0]
		for i, uri := range s.WorkspaceFolders {
			if removed[uri] {
				continue
			}

			workspaceFolders = append(workspaceFolders, uri)
			lowerWorkspaceFolders = append(lowerWorkspaceFolders, s.lowerWorkspaceFolders[i])
		}

		s.WorkspaceFolders = workspaceFolders
		s.lowerWorkspaceFolders = lowerWorkspaceFolders
	}

	for _, folder := range params.Event.Added {
		uri := s.normalizeURI(folder.URI)
		if uri == "" {
			continue
		}

		if slices.Contains(s.WorkspaceFolders, uri) {
			continue
		}

		s.WorkspaceFolders = append(s.WorkspaceFolders, uri)
		s.lowerWorkspaceFolders = append(s.lowerWorkspaceFolders, strings.ToLower(s.uriToPath(uri)))
	}

	if len(s.WorkspaceFolders) > 0 {
		s.RootURI = s.WorkspaceFolders[0]
		s.lowerRootPath = s.lowerWorkspaceFolders[0]
	} else {
		s.RootURI = ""
		s.lowerRootPath = ""
	}

	librariesChanged := false
	if params.LibraryPaths != nil {
		librariesChanged = s.setLibraryPaths(s.buildConfiguredLibraryPaths(*params.LibraryPaths))
	}
	if librariesChanged || !slices.Equal(previousFolders, s.WorkspaceFolders) {
		s.refreshWorkspace()
	}
}

func (s *Server) handleWillRenameFiles(req Request) {
	var params WillRenameFilesParams

	if err := json.Unmarshal(req.Params, &params); err != nil {
		s.Log.Errorf(s.message("log.server.rename-error"), err)

		return
	}

	edit := s.computeRequirePathUpdates(params.Files)

	WriteMessage(s.Writer, Response{
		RPC:    "2.0",
		ID:     req.ID,
		Result: edit,
	})
}

// computeRequirePathUpdates scans all open documents for require()/dofile()/loadfile()
// calls referencing old paths and returns a WorkspaceEdit to update them.
func (s *Server) computeRequirePathUpdates(renames []FileRename) WorkspaceEdit {
	changes := make(map[string][]TextEdit)

	// Build a map from old base name to new relative path for quick lookup.
	type renameMapping struct {
		oldURI string
		newURI string
	}

	mappings := make([]renameMapping, 0, len(renames))
	for _, r := range renames {
		if r.OldURI == r.NewURI {
			continue
		}

		r.OldURI = s.normalizeURI(r.OldURI)
		r.NewURI = s.normalizeURI(r.NewURI)

		mappings = append(mappings, renameMapping{oldURI: r.OldURI, newURI: r.NewURI})
	}

	if len(mappings) == 0 {
		return WorkspaceEdit{Changes: changes}
	}

	// Compute old/new paths to build string replacements.
	type pathMapping struct {
		oldPath string
		newPath string
	}

	pathMappings := make([]pathMapping, 0, len(mappings))
	for _, m := range mappings {
		oldPath := s.uriToPath(m.oldURI)
		newPath := s.uriToPath(m.newURI)
		if oldPath == "" || newPath == "" {
			continue
		}

		pathMappings = append(pathMappings, pathMapping{oldPath: oldPath, newPath: newPath})
	}

	if len(pathMappings) == 0 {
		return WorkspaceEdit{Changes: changes}
	}

	for uri, doc := range s.Documents {
		if doc.IsFiveMManifest {
			if doc.Tree != nil {
				manifestDir := filepath.Dir(s.uriToPath(uri))
				for i := 1; i < len(doc.Tree.Nodes); i++ {
					node := doc.Tree.Nodes[i]
					if (node.Kind != ast.KindCallExpr && node.Kind != ast.KindMethodCall) || (node.Parent != ast.InvalidNode && int(node.Parent) < len(doc.Tree.Nodes) && (doc.Tree.Nodes[node.Parent].Kind == ast.KindCallExpr || doc.Tree.Nodes[node.Parent].Kind == ast.KindMethodCall) && doc.Tree.Nodes[node.Parent].Left == ast.NodeID(i)) {
						continue
					}

					_, _, _, entries, ok := s.fiveMManifestEntriesForCall(doc, ast.NodeID(i))
					if !ok {
						continue
					}
					for _, entry := range entries {
						if entry.Value == "" || strings.HasPrefix(entry.Value, "@") || strings.ContainsAny(entry.Value, "*?") || !isFiveMManifestPathDirective(entry.EmittedName) {
							continue
						}
						resolved := filepath.Clean(filepath.Join(manifestDir, filepath.FromSlash(entry.Value)))
						for _, pm := range pathMappings {
							if filepath.Clean(pm.oldPath) != resolved {
								continue
							}
							rel, err := filepath.Rel(manifestDir, pm.newPath)
							if err != nil {
								continue
							}
							newValue := filepath.ToSlash(rel)
							start := doc.Tree.Offset(entry.ValueRange.Start.Line, entry.ValueRange.Start.Character)
							end := doc.Tree.Offset(entry.ValueRange.End.Line, entry.ValueRange.End.Character)
							if end <= start || end > uint32(len(doc.Source())) {
								continue
							}
							raw := doc.Source()[start:end]
							quote := "\""
							if len(raw) > 0 && raw[0] == '\'' {
								quote = "'"
							}
							changes[uri] = append(changes[uri], TextEdit{Range: entry.ValueRange, NewText: quote + newValue + quote})
							break
						}
					}
				}
			}
		}
		if doc.Tree == nil {
			continue
		}

		var edits []TextEdit

		for id := ast.NodeID(1); id < ast.NodeID(len(doc.Tree.Nodes)); id++ {
			node := &doc.Tree.Nodes[id]
			if node.Kind != ast.KindCallExpr {
				continue
			}

			funcNode := &doc.Tree.Nodes[node.Left]
			if funcNode.Kind != ast.KindIdent {
				continue
			}

			funcName := doc.Source()[funcNode.Start:funcNode.End]
			if !bytes.Equal(funcName, []byte("require")) &&
				!bytes.Equal(funcName, []byte("dofile")) &&
				!bytes.Equal(funcName, []byte("loadfile")) {
				continue
			}

			if node.Count == 0 || int(node.Extra) >= len(doc.Tree.ExtraList) {
				continue
			}

			argID := doc.Tree.ExtraList[node.Extra]
			res, ok := doc.evalNode(argID, 0)
			if !ok || res.kind != ast.KindString {
				continue
			}

			currentPath := res.str

			// Resolve the current path relative to document's directory.
			basePath := s.uriToPath(uri)
			documentDir := filepath.Dir(basePath)

			resolvedPath := filepath.Join(documentDir, currentPath)
			if filepath.Ext(resolvedPath) == "" {
				resolvedPath += ".lua"
			}

			// Check if this resolved path matches any renamed file.
			var matchedNewPath string
			for _, pm := range pathMappings {
				if resolvedPath == pm.oldPath {
					// Compute the new relative path from the document's directory.
					rel, err := filepath.Rel(documentDir, pm.newPath)
					if err != nil {
						continue
					}

					// Strip .lua extension if the original didn't have it.
					if filepath.Ext(currentPath) == "" {
						rel = rel[:len(rel)-len(".lua")]
					}

					// Normalize to forward slashes for Lua.
					rel = filepath.ToSlash(rel)

					matchedNewPath = rel

					break
				}
			}

			if matchedNewPath == "" {
				continue
			}

			argNode := doc.Tree.Nodes[argID]
			startLine, startChar := doc.Tree.Position(argNode.Start)
			endLine, endChar := doc.Tree.Position(argNode.End)

			edits = append(edits, TextEdit{
				Range: Range{
					Start: Position{Line: startLine, Character: startChar},
					End:   Position{Line: endLine, Character: endChar},
				},
				NewText: `"` + matchedNewPath + `"`,
			})
		}

		if len(edits) > 0 {
			changes[uri] = append(changes[uri], edits...)
		}
	}

	return WorkspaceEdit{Changes: changes}
}

func (s *Server) sendShowMessage(msgType int, message string) {
	WriteMessage(s.Writer, OutgoingNotification{
		RPC:    "2.0",
		Method: "window/showMessage",
		Params: ShowMessageParams{Type: msgType, Message: message},
	})
}

func (s *Server) handleShutdown(req Request) {
	s.shutdownReceived = true
	err := WriteMessage(s.Writer, Response{RPC: "2.0", ID: req.ID, Result: nil})
	if err != nil {
		s.Log.Errorf(s.message("log.server.shutdown-error"), err)
	}
}

func (s *Server) handleExit() {
	s.Log.Println(s.message("log.server.exit"))
	RecordTelemetry(WithTraceContext(context.Background(), s.trace), "lugo.lsp.lifecycle", map[string]any{"action": "exit"})
	// os.Exit bypasses deferred shutdown; sync the bounded local journal first.
	FlushTelemetry()

	if s.shutdownReceived {
		os.Exit(0)
	}
	os.Exit(1)
}

func (s *Server) getRequireModName(doc *Document, callID ast.NodeID) string {
	if callID == ast.InvalidNode || int(callID) >= len(doc.Tree.Nodes) {
		return ""
	}

	node := doc.Tree.Nodes[callID]
	if node.Kind != ast.KindCallExpr {
		return ""
	}

	if int(node.Left) >= len(doc.Tree.Nodes) {
		return ""
	}

	funcNode := doc.Tree.Nodes[node.Left]
	if funcNode.Kind != ast.KindIdent {
		return ""
	}

	funcName := doc.Source()[funcNode.Start:funcNode.End]
	if !bytes.Equal(funcName, []byte("require")) {
		return ""
	}

	if node.Count == 0 || node.Extra >= uint32(len(doc.Tree.ExtraList)) {
		return ""
	}

	argID := doc.Tree.ExtraList[node.Extra]

	res, ok := doc.evalNode(argID, 0)
	if ok && res.kind == ast.KindString {
		return res.str
	}

	return ""
}
