package lsp

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/ast"
	"github.com/FRFlo/lugo/token"
)

type DepInfo struct {
	IsDep bool
	Msg   string
}

// workspaceDiagnosticFacts is an immutable snapshot used only while a
// workspace diagnostic publication is in progress. Cross-file FiveM checks
// otherwise re-scan every document for every diagnostic, which becomes O(D²).
type workspaceDiagnosticFacts struct {
	graphDiagnostics []Diagnostic
	commands         []fiveMCommandUse
	mappings         []fiveMKeyMapping
	aces             map[string]bool
	convars          fiveMConvarFacts
	nui              map[string]nuiResourceFacts
	serverConfigs    map[string]fiveMServerConfig
	serverHandlers   map[string][]fiveMConfigEventHandler
}

var workspaceDiagnosticFactCaches sync.Map // map[*Server]*workspaceDiagnosticFacts

func (s *Server) beginWorkspaceDiagnosticFacts() *workspaceDiagnosticFacts {
	facts := &workspaceDiagnosticFacts{
		convars:        s.collectFiveMConvars(),
		nui:            s.collectFiveMNUIResourceFacts(),
		serverConfigs:  make(map[string]fiveMServerConfig),
		serverHandlers: make(map[string][]fiveMConfigEventHandler),
	}
	if s.DiagFiveMServerConfig {
		for _, path := range s.fiveMServerConfigPaths() {
			facts.serverConfigs[path] = readFiveMServerConfig(path)
		}
		facts.serverHandlers = s.collectFiveMConfigEventHandlers()
	}
	facts.commands, facts.mappings, facts.aces = s.collectFiveMCommands()
	if s.GlobalIndex != nil {
		_, facts.graphDiagnostics = s.GlobalIndex.TopologicalSort()
	}
	workspaceDiagnosticFactCaches.Store(s, facts)
	return facts
}

func (s *Server) workspaceDiagnosticFacts() *workspaceDiagnosticFacts {
	facts, _ := workspaceDiagnosticFactCaches.Load(s)
	if facts == nil {
		return nil
	}
	return facts.(*workspaceDiagnosticFacts)
}

func (s *Server) endWorkspaceDiagnosticFacts(facts *workspaceDiagnosticFacts) {
	workspaceDiagnosticFactCaches.CompareAndDelete(s, facts)
}

// buildFiveMAssetInventoryDiagnostics validates local manifest asset paths
// against the resource's filesystem. Cross-resource @ paths are deliberately
// left to the cross-resource include resolver.
func (s *Server) buildFiveMAssetInventoryDiagnostics(doc *Document) []Diagnostic {
	if s == nil || doc == nil || !doc.IsFiveMManifest {
		return nil
	}

	res := s.parseFiveMManifest(doc)
	if res == nil || res.Manifest == nil {
		return nil
	}

	root := s.uriToPath(res.RootURI)
	if root == "" {
		root = res.RootURI
	}
	paths := make([]string, 0)
	failures := map[string]int{"permission": 0, "not_found": 0, "other": 0}
	failureCount := 0
	recordFailure := func(err error) {
		class := "other"
		if os.IsPermission(err) {
			class = "permission"
		} else if os.IsNotExist(err) {
			class = "not_found"
		}
		failureCount++
		failures[class]++
	}
	walkErr := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			recordFailure(err)
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			recordFailure(err)
			return nil
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	if walkErr != nil {
		recordFailure(walkErr)
	}
	if failureCount > 0 {
		// Counts are capped and error details/paths are deliberately excluded.
		capCount := func(count int) int {
			if count > 1000 {
				return 1000
			}
			return count
		}
		RecordTelemetry(WithTraceContext(context.Background(), s.trace), "lugo.fivem.asset_inventory.filesystem_failure", map[string]any{
			"failure_count":    capCount(failureCount),
			"permission_count": capCount(failures["permission"]),
			"not_found_count":  capCount(failures["not_found"]),
			"other_count":      capCount(failures["other"]),
			"degraded":         true,
		})
	}
	// Preserve the old behavior on a root-level walk failure. Per-entry failures
	// retain a partial inventory so diagnostics can still report useful results.
	if walkErr != nil {
		return nil
	}
	inventory := NewFiveMAssetInventory(paths)

	out := make([]Diagnostic, 0)
	for _, entry := range res.Manifest.Entries {
		if entry.LoaderInjected || entry.ReservedKey {
			continue
		}

		asset := &FiveMResource{}
		switch entry.EmittedName {
		case "ui_page":
			asset.UIPage = entry.Value
		case "client_script":
			asset.ClientGlobs = []string{entry.Value}
		case "server_script":
			asset.ServerGlobs = []string{entry.Value}
		case "shared_script", "file":
			asset.SharedGlobs = []string{entry.Value}
		default:
			continue
		}

		for _, issue := range inventory.Validate(asset) {
			var code, message string
			switch issue.Kind {
			case FiveMAssetIssueMissing:
				code = "fivem-asset-missing"
				message = fmt.Sprintf("Asset %q was not found in this resource.", issue.Path)
			case FiveMAssetIssueEmptyGlob:
				code = "fivem-asset-empty-glob"
				if issue.Path == "" {
					message = "Asset path is empty."
				} else {
					message = fmt.Sprintf("Asset glob %q matches no files in this resource.", issue.Path)
				}
			case FiveMAssetIssuePathTraversal:
				code = "fivem-asset-path-traversal"
				message = fmt.Sprintf("Asset path %q must not traverse outside the resource.", issue.Path)
			case FiveMAssetIssueCaseMismatch:
				code = "fivem-asset-case-mismatch"
				message = fmt.Sprintf("Asset path %q differs from the filesystem only by letter case.", issue.Path)
			}
			out = append(out, Diagnostic{Range: entry.ValueRange, Severity: SeverityWarning, Code: code, Message: message})
		}
	}
	return out
}

func (s *Server) buildFiveMResourceGraphDiagnostics(doc *Document) []Diagnostic {
	if s == nil || doc == nil || !doc.IsFiveMManifest || s.FiveMResourceGraph == nil || s.GlobalIndex == nil {
		return nil
	}
	res := s.parseFiveMManifest(doc)
	if res == nil || res.Manifest == nil {
		return nil
	}
	node := s.FiveMResourceGraph.NodeByRoot(res.RootURI)
	if node == nil {
		return nil
	}
	identity := normalizeFiveMResourceAlias(res.Name)
	var graphDiags []Diagnostic
	if facts := s.workspaceDiagnosticFacts(); facts != nil {
		graphDiags = facts.graphDiagnostics
	} else {
		_, graphDiags = s.GlobalIndex.TopologicalSort()
	}
	out := make([]Diagnostic, 0, len(res.Manifest.Entries))
	for _, entry := range res.Manifest.Entries {
		if entry.LoaderInjected || entry.ReservedKey || (entry.EmittedName != "dependency" && entry.EmittedName != "dependencie") {
			continue
		}
		dep := normalizeFiveMResourceAlias(entry.Value)
		if dep == "" {
			continue
		}
		if dep == identity {
			out = append(out, Diagnostic{Range: entry.ValueRange, Severity: SeverityWarning, Code: "fivem-self-dependency", Message: fmt.Sprintf("Resource '%s' depends on itself.", identity)})
			continue
		}
		if target := s.FiveMResourceGraph.ByName[dep]; target == nil {
			providers := s.FiveMResourceGraph.ByProvide[dep]
			switch len(providers) {
			case 0:
				out = append(out, Diagnostic{Range: entry.ValueRange, Severity: SeverityWarning, Code: "fivem-missing-dependency", Message: fmt.Sprintf("Resource dependency '%s' was not found.", dep)})
			default:
				if len(providers) > 1 {
					out = append(out, Diagnostic{Range: entry.ValueRange, Severity: SeverityWarning, Code: "fivem-ambiguous-dependency", Message: fmt.Sprintf("Resource dependency '%s' is provided by multiple resources.", dep)})
				}
			}
		}
		for _, graphDiag := range graphDiags {
			if graphDiag.Code == "fivem-circular-dependency" && strings.Contains(graphDiag.Message, string(identity)) && strings.Contains(graphDiag.Message, dep) {
				graphDiag.Range = entry.ValueRange
				out = append(out, graphDiag)
				break
			}
		}
	}
	return out
}

// buildFiveMResourceExportContractDiagnostics validates the declarative export
// contract without participating in export lookup. Keeping this separate from
// getFiveMResourceExportDefinitions is intentional: diagnostics must not alter
// resolution or inference behavior.
func (s *Server) buildFiveMResourceExportContractDiagnostics(doc *Document) []Diagnostic {
	if s == nil || doc == nil || s.FiveMResourceGraph == nil {
		return nil
	}

	root := s.getDocResourceRoot(doc)
	res := s.resolveFiveMResourceByRoot(root)
	if res == nil {
		return nil
	}

	declared := make(map[string]bool, len(res.ClientExports)+len(res.ServerExports))
	for _, name := range res.ClientExports {
		declared[name] = true
	}
	for _, name := range res.ServerExports {
		declared[name] = true
	}

	out := make([]Diagnostic, 0, 4)
	if doc.IsFiveMManifest {
		seen := make(map[string]bool)
		if res.Manifest != nil {
			for _, entry := range res.Manifest.Entries {
				if entry.LoaderInjected || entry.ReservedKey || entry.Value == "" {
					continue
				}
				if entry.EmittedName != "export" && entry.EmittedName != "client_export" && entry.EmittedName != "server_export" {
					continue
				}
				if seen[entry.Value] {
					out = append(out, Diagnostic{
						Range: entry.ValueRange, Severity: SeverityWarning,
						Code:    "fivem-duplicate-export",
						Message: fmt.Sprintf("Export '%s' is declared more than once in resource '%s'.", entry.Value, res.Name),
					})
				}
				seen[entry.Value] = true

				if len(s.exportImplementations(res, entry.Value)) == 0 {
					out = append(out, Diagnostic{
						Range: entry.ValueRange, Severity: SeverityWarning,
						Code:    "fivem-export-missing-implementation",
						Message: fmt.Sprintf("Resource '%s' declares export '%s' but no implementation was found.", res.Name, entry.Value),
					})
				}
			}
		}
		return out
	}

	implementationCounts := make(map[string]int)
	for _, implementation := range s.exportImplementations(res, "") {
		implementationCounts[implementation.Name]++
	}
	for _, exp := range doc.FiveMLuaExports {
		if implementationCounts[exp.Name] > 1 {
			out = append(out, Diagnostic{
				Range: getNodeRange(doc.Tree, exp.NodeID), Severity: SeverityWarning,
				Code:    "fivem-duplicate-export",
				Message: fmt.Sprintf("Export '%s' is implemented more than once in resource '%s'.", exp.Name, res.Name),
			})
		}
		if !declared[exp.Name] {
			out = append(out, Diagnostic{
				Range: getNodeRange(doc.Tree, exp.NodeID), Severity: SeverityWarning,
				Code:    "fivem-export-not-declared",
				Message: fmt.Sprintf("Resource '%s' implements export '%s' but it is not declared in the manifest.", res.Name, exp.Name),
			})
		}
	}
	return out
}

func (s *Server) exportImplementations(res *FiveMResource, name string) []FiveMLuaExport {
	if s == nil || res == nil {
		return nil
	}
	var out []FiveMLuaExport
	for _, doc := range s.Documents {
		if doc != nil && s.getDocResourceRoot(doc) == res.RootURI {
			for _, exp := range doc.FiveMLuaExports {
				if name == "" || exp.Name == name {
					out = append(out, exp)
				}
			}
		}
	}
	return out
}

func (s *Server) publishWorkspaceDiagnostics(progress ...func(int, int)) {
	start := time.Now()
	telemetryCtx := WithTraceContext(context.Background(), s.trace)
	RecordTelemetry(telemetryCtx, "lugo.diagnostics_workspace.start", map[string]any{})
	facts := s.beginWorkspaceDiagnosticFacts()
	defer s.endWorkspaceDiagnosticFacts(facts)

	var diagCount int
	total := 0
	if len(progress) > 0 {
		for uri, doc := range s.Documents {
			if doc != nil && !isNUIAssetURI(uri) && (doc.IsWorkspace || s.OpenFiles[uri]) {
				total++
			}
		}
	}

	for uri, doc := range s.Documents {
		if doc != nil && isNUIAssetURI(uri) {
			continue
		}
		if doc.IsWorkspace || s.OpenFiles[uri] {
			s.publishDiagnostics(uri)

			diagCount++
			if len(progress) > 0 && (diagCount%25 == 0 || diagCount == total) {
				progress[0](diagCount, total)
			}
		}
	}

	// NUI assets are kept out of the Lua parser/index. Publish their contract
	// diagnostics separately so handler locations remain useful.
	nuiSeen := make(map[string]bool)
	var nuiState *nuiDiagnosticState
	if !s.IsCI {
		nuiState = s.nuiDiagnosticState()
		nuiState.mu.Lock()
		defer func() {
			empty := len(nuiState.published) == 0
			nuiState.mu.Unlock()
			if empty {
				nuiDiagnosticStates.CompareAndDelete(s, nuiState)
			}
		}()
	}
	for _, resource := range facts.nui {
		for _, asset := range resource.files {
			if nuiSeen[asset.uri] {
				continue
			}
			nuiSeen[asset.uri] = true
			assetDoc := &Document{Server: s, URI: asset.uri, Path: s.uriToPath(asset.uri), Tree: newNUISourceView(asset.src), FiveMProfile: resource.profile, FiveMProfileCached: true}
			assetStarted := time.Now()
			RecordTelemetry(telemetryCtx, "lugo.diagnostics_document.start", map[string]any{})
			diags := s.buildFiveMNUIContractDiagnostics(assetDoc)
			assetProperties := diagnosticTelemetryProperties(diags)
			assetProperties["duration_ms"] = time.Since(assetStarted).Milliseconds()
			RecordTelemetry(telemetryCtx, "lugo.diagnostics_document.finish", assetProperties)
			if s.IsCI {
				if len(diags) != 0 {
					s.printCIDiagnostics(asset.uri, diags)
				}
				continue
			}
			if len(diags) == 0 {
				if _, published := nuiState.published[asset.uri]; published {
					WriteMessage(s.Writer, OutgoingNotification{RPC: "2.0", Method: "textDocument/publishDiagnostics", Params: PublishDiagnosticsParams{URI: asset.uri, Diagnostics: []Diagnostic{}}})
					delete(nuiState.published, asset.uri)
				}
				continue
			}
			nuiState.published[asset.uri] = struct{}{}
			WriteMessage(s.Writer, OutgoingNotification{RPC: "2.0", Method: "textDocument/publishDiagnostics", Params: PublishDiagnosticsParams{URI: asset.uri, Diagnostics: diags}})
		}
	}
	if !s.IsCI {
		for assetURI := range nuiState.published {
			if nuiSeen[assetURI] {
				continue
			}
			WriteMessage(s.Writer, OutgoingNotification{RPC: "2.0", Method: "textDocument/publishDiagnostics", Params: PublishDiagnosticsParams{URI: assetURI, Diagnostics: []Diagnostic{}}})
			delete(nuiState.published, assetURI)
		}
	}
	s.publishFiveMServerConfigDiagnostics()

	took := time.Since(start)

	s.Log.Printf("Published diagnostics for %d files in %s\n", diagCount, took)
	RecordTelemetry(telemetryCtx, "lugo.diagnostics_workspace.finish", map[string]any{
		"duration_ms": took.Milliseconds(),
		"documents":   diagCount,
	})
}

// diagnosticTelemetryProperties reports aggregate, non-identifying diagnostic
// metadata. It intentionally never includes diagnostic codes, messages, ranges,
// or document information.
func diagnosticTelemetryProperties(diags []Diagnostic) map[string]any {
	properties := map[string]any{
		"total":         len(diags),
		"error_count":   0,
		"warning_count": 0,
		"info_count":    0,
		"hint_count":    0,
		"parse_count":   0,
		"fivem_count":   0,
		"lua_count":     0,
	}
	for _, diag := range diags {
		switch diag.Severity {
		case SeverityError:
			properties["error_count"] = properties["error_count"].(int) + 1
		case SeverityWarning:
			properties["warning_count"] = properties["warning_count"].(int) + 1
		case SeverityInformation:
			properties["info_count"] = properties["info_count"].(int) + 1
		case SeverityHint:
			properties["hint_count"] = properties["hint_count"].(int) + 1
		}
		switch {
		case diag.Code == "parse-error":
			properties["parse_count"] = properties["parse_count"].(int) + 1
		case strings.HasPrefix(diag.Code, "fivem-") || diag.Code == "unaccounted-file":
			properties["fivem_count"] = properties["fivem_count"].(int) + 1
		default:
			properties["lua_count"] = properties["lua_count"].(int) + 1
		}
	}
	return properties
}

func (s *Server) publishDiagnostics(uri string) {
	// Keep the already published size diagnostic while the editor's current
	// contents are too large to index; the cached document may be stale.
	if s.oversizedOpenFiles[uri] {
		return
	}
	// During workspace indexing, suppress diagnostics for background-indexed files
	// but allow explicitly opened documents to receive diagnostics immediately.
	// This prevents the "first-touch diagnostics gap" where opencode's 5s timeout
	// expires before indexing completes. Cross-file diagnostics (undefined globals,
	// FiveM checks) may be incomplete during indexing, but will be corrected by
	// publishWorkspaceDiagnostics() when indexing finishes.
	if s.IsIndexing && !s.OpenFiles[uri] {
		return
	}

	if strings.HasPrefix(uri, embeddedStdlibURIPrefix) {
		return
	}

	doc, ok := s.Documents[uri]
	if !ok || doc == nil {
		return
	}

	started := time.Now()
	telemetryCtx := WithTraceContext(context.Background(), s.trace)
	RecordTelemetry(telemetryCtx, "lugo.diagnostics_document.start", map[string]any{})
	defer func() {
		properties := diagnosticTelemetryProperties(s.diagBuf)
		properties["duration_ms"] = time.Since(started).Milliseconds()
		RecordTelemetry(telemetryCtx, "lugo.diagnostics_document.finish", properties)
	}()

	emitDiagnostics := func(diags []Diagnostic) {
		if s.IsCI {
			s.printCIDiagnostics(uri, diags)
		} else {
			params := PublishDiagnosticsParams{URI: uri, Diagnostics: diags}
			if version, ok := s.documentVersions[uri]; ok {
				params.Version = &version
			}
			WriteMessage(s.Writer, OutgoingNotification{
				RPC:    "2.0",
				Method: "textDocument/publishDiagnostics",
				Params: params,
			})
		}
	}

	// Closed documents may retain their AST after source eviction. Their source
	// ranges cannot be inspected for fresh diagnostics, so clear any previously
	// published diagnostics without walking source-backed FiveM checks.
	if doc.Source() == nil {
		s.diagBuf = s.diagBuf[:0]
		emitDiagnostics(s.diagBuf)
		return
	}

	applyDiagnosticSuppression := func() {
		n := 0

		for _, diag := range s.diagBuf {
			line := diag.Range.Start.Line

			if s.isDiagnosticDisabled(doc, line, diag.Code) {
				continue
			}

			s.diagBuf[n] = diag
			n++
		}

		s.diagBuf = s.diagBuf[:n]
	}

	s.diagBuf = s.diagBuf[:0]

	for _, err := range doc.Errors {
		r := getRange(doc.Tree, err.Start, err.End)

		if r.Start == r.End {
			r.End.Character++
		}

		s.diagBuf = append(s.diagBuf, Diagnostic{
			Range:    r,
			Severity: SeverityError,
			Code:     "parse-error",
			Message:  err.Message,
		})
	}

	profile := s.getDocumentFiveMProfile(doc)
	if profile.Kind == FiveMProfileManifest {
		s.diagBuf = append(s.diagBuf, s.buildFiveMManifestDiagnostics(doc)...)
		s.diagBuf = append(s.diagBuf, s.buildFiveMAssetInventoryDiagnostics(doc)...)
		s.diagBuf = append(s.diagBuf, s.buildFiveMResourceGraphDiagnostics(doc)...)
		s.diagBuf = append(s.diagBuf, s.buildFiveMResourceExportContractDiagnostics(doc)...)
		s.diagBuf = append(s.diagBuf, s.buildFiveMConvarDiagnostics(doc)...)
		applyDiagnosticSuppression()
		emitDiagnostics(s.diagBuf)

		return
	}

	if s.visibilityCache == nil {
		s.visibilityCache = make(map[*Document]bool, 128)
	} else {
		clear(s.visibilityCache)
	}

	canSee := func(tgtDoc *Document) bool {
		if res, ok := s.visibilityCache[tgtDoc]; ok {
			return res
		}

		res := s.canSeeSymbol(doc, tgtDoc)

		s.visibilityCache[tgtDoc] = res

		return res
	}

	exportBridgeProfile := s.getFiveMExportBridgeProfile(doc)
	if profile.HasResource() {
		if res := s.FiveMResourceGraph.ResourceByRoot(profile.ResourceRoot); res != nil {
			env := s.getDocFileEnv(res, doc)
			if env == EnvUnknown && profile.Kind == FiveMProfilePlainLua {
				if s.DiagFiveMUnaccountedFile {
					s.diagBuf = append(s.diagBuf, Diagnostic{
						Range:    Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 0}},
						Severity: SeverityWarning,
						Code:     "unaccounted-file",
						Message:  "This file is not referenced in the resource manifest (fxmanifest.lua). Its globals are isolated and it cannot access other files in the resource.",
					})
				}
			}
		}

		for i := 1; i < len(doc.Tree.Nodes); i++ {
			node := doc.Tree.Nodes[i]

			// 1. Check for valid export access
			if node.Kind == ast.KindMethodCall || node.Kind == ast.KindMemberExpr {
				if resObj, exportRes := s.resolveFiveMExportResource(doc, node.Left); exportRes != "" {
					if resObj != nil {
						var (
							methodName string
							errNode    ast.NodeID
						)

						switch node.Kind {
						case ast.KindMethodCall:
							rightNode := doc.Tree.Nodes[node.Right]
							methodName = string(doc.Source()[rightNode.Start:rightNode.End])
							errNode = node.Right
						case ast.KindMemberExpr:
							rightNode := doc.Tree.Nodes[node.Right]
							methodName = string(doc.Source()[rightNode.Start:rightNode.End])
							errNode = node.Right
						}

						if methodName != "" {
							_, isExported := s.getFiveMResourceExportDefinitions(resObj, methodName)
							if !isExported && s.DiagFiveMUnknownExport {
								s.diagBuf = append(s.diagBuf, Diagnostic{
									Range:    getNodeRange(doc.Tree, errNode),
									Severity: SeverityWarning,
									Code:     "fivem-unknown-export",
									Message:  fmt.Sprintf("Resource '%s' does not export '%s'.", exportRes, methodName),
								})
							}
						}
					}
				}
			}

			// 2. Check for valid resource in exports
			if exportBridgeProfile.Kind == FiveMProfileExportBridge && (node.Kind == ast.KindMemberExpr || node.Kind == ast.KindIndexExpr) {
				if doc.Tree.Nodes[node.Left].Kind == ast.KindIdent {
					leftNode := doc.Tree.Nodes[node.Left]
					if bytes.Equal(doc.Source()[leftNode.Start:leftNode.End], []byte("exports")) && doc.referenceAt(node.Left) == ast.InvalidNode {
						var (
							resName string
							errNode ast.NodeID
						)

						switch node.Kind {
						case ast.KindMemberExpr:
							rightNode := doc.Tree.Nodes[node.Right]
							resName = string(doc.Source()[rightNode.Start:rightNode.End])
							errNode = node.Right
						case ast.KindIndexExpr:
							rightNode := doc.Tree.Nodes[node.Right]
							if rightNode.Kind == ast.KindString {
								resName = unquoteLuaString(string(doc.Source()[rightNode.Start:rightNode.End]))
								errNode = node.Right
							}
						}

						if resName != "" && errNode != ast.InvalidNode && s.DiagFiveMUnknownResource {
							if s.resolveFiveMResource(strings.ToLower(resName)) == nil {
								bestMatch := s.suggestFiveMResourceName(resName)

								msg := fmt.Sprintf("Unknown FiveM resource '%s'.", resName)

								var diagData any

								if bestMatch != "" {
									msg = fmt.Sprintf("Unknown FiveM resource '%s'. Did you mean '%s'?", resName, bestMatch)
									diagData = bestMatch
								}

								s.diagBuf = append(s.diagBuf, Diagnostic{
									Range:    getNodeRange(doc.Tree, errNode),
									Severity: SeverityWarning,
									Code:     "fivem-unknown-resource",
									Message:  msg,
									Data:     diagData,
								})
							}
						}
					}
				}
			}
		}
	}

	s.diagBuf = append(s.diagBuf, s.buildFiveMResourceExportContractDiagnostics(doc)...)
	s.diagBuf = append(s.diagBuf, s.buildFiveMNUIContractDiagnostics(doc)...)
	s.diagBuf = append(s.diagBuf, s.buildFiveMStateBagDiagnostics(doc)...)
	s.diagBuf = append(s.diagBuf, s.buildFiveMEntityLifecycleDiagnostics(doc)...)
	s.diagBuf = append(s.diagBuf, s.buildFiveMCommandDiagnostics(doc)...)
	s.diagBuf = append(s.diagBuf, s.buildFiveMConvarDiagnostics(doc)...)
	s.diagBuf = append(s.diagBuf, s.buildFiveMOALVectorDiagnostics(doc)...)
	s.diagBuf = append(s.diagBuf, s.buildFiveMGTAAnimationNumericDiagnostics(doc)...)

	// FiveM-specific event diagnostics (optional)
	// Run the unknown-event diagnostic check if enabled, before emitting diagnostics
	if s.DiagFiveMUnknownEvent {
		s.diagFiveMUnknownEvent(doc)
	}
	// Run the event-direction diagnostic (TriggerServerEvent/TriggerClientEvent direction)
	if s.DiagFiveMEventDirection {
		s.diagFiveMEventDirection(doc)
	}
	if s.DiagFiveMEventPayload {
		s.diagFiveMEventPayload(doc)
	}
	if s.DiagFiveMServerConfig {
		s.diagBuf = append(s.diagBuf, s.fiveMEventLoadOrderDiagnostics(doc)...)
	}
	if s.DiagFiveMTrustBoundary {
		s.buildFiveMTrustBoundaryDiagnostics(doc)
	}
	// Run the unregistered net event diagnostic for this doc
	if s.DiagFiveMUnregisteredNetEvent {
		s.diagFiveMUnregisteredNetEvent(doc)
	}
	if s.DiagFiveMPerformance && profile.HasResource() {
		s.diagBuf = append(s.diagBuf, s.buildFiveMPerformanceDiagnostics(doc)...)
	}
	if s.DiagFiveMSQL && profile.HasResource() {
		s.diagBuf = append(s.diagBuf, s.buildFiveMSQLDiagnostics(doc)...)
	}
	s.diagBuf = append(s.diagBuf, s.buildFiveMSourceAfterYieldDiagnostics(doc)...)
	if doc.IsMeta {
		applyDiagnosticSuppression()
		emitDiagnostics(s.diagBuf)

		return
	}

	// 2. Undefined Globals
	if s.DiagUndefinedGlobals {
		if s.suggestCache == nil {
			s.suggestCache = make(map[string]string, 256)
		} else {
			clear(s.suggestCache)
		}

		suggestCache := s.suggestCache

		for _, refID := range doc.Resolver.GlobalRefs {
			node := doc.Tree.Nodes[refID]
			if node.Start >= node.End || node.End > uint32(len(doc.Source())) {
				continue
			}

			identBytes := doc.Source()[node.Start:node.End]

			if len(identBytes) == 1 && identBytes[0] == '_' {
				continue
			}

			if s.isKnownGlobal(doc, identBytes) {
				continue
			}

			if bytes.Equal(identBytes, []byte("source")) && s.isFiveMServerEventSourceReference(doc, refID) {
				continue
			}

			if s.isGlobalGuarded(doc, refID, identBytes) {
				continue
			}

			hash := ast.HashBytes(identBytes)
			identStr := ast.String(identBytes)
			key := GlobalKey{ReceiverHash: 0, PropHash: hash}

			var exists bool

			if syms := s.visibleGlobalSymbolsFromEntries(doc, s.GlobalIndex.SymbolsByHash(key), 1); len(syms) > 0 {
				exists = true
			}

			if !exists {
				suggestion, ok := suggestCache[identStr]
				if !ok {
					suggestion = s.suggestGlobal(doc, identStr)
					suggestCache[identStr] = suggestion
				}

				msg := "Undefined global '" + identStr + "'."

				var diagData any

				if suggestion != "" {
					msg = "Undefined global '" + identStr + "'. Did you mean '" + suggestion + "'?"
					diagData = suggestion
				}

				s.diagBuf = append(s.diagBuf, Diagnostic{
					Range:    getNodeRange(doc.Tree, refID),
					Severity: SeverityWarning,
					Code:     "undefined-global",
					Message:  msg,
					Data:     diagData,
				})
			}
		}
	}

	// 3. Implicit Globals
	if s.DiagImplicitGlobals {
		for _, defID := range doc.Resolver.GlobalDefs {
			node := doc.Tree.Nodes[defID]

			if node.Start >= node.End || node.End > uint32(len(doc.Source())) {
				continue
			}

			identBytes := doc.Source()[node.Start:node.End]

			if len(identBytes) == 1 && identBytes[0] == '_' {
				continue
			}

			if s.isKnownGlobal(doc, identBytes) {
				continue
			}

			if isRootLevel(doc.Tree, defID) {
				continue
			}

			hash := ast.HashBytes(identBytes)
			key := GlobalKey{ReceiverHash: 0, PropHash: hash}

			var isDefinedAtRoot bool

			if entries := s.GlobalIndex.SymbolsByHash(key); len(entries) > 0 {
				for _, entry := range entries {
					if entry == nil || !entry.IsRoot {
						continue
					}

					if symDoc, docOk := s.Documents[entry.URI]; docOk {
						if !canSee(symDoc) {
							continue
						}

						isDefinedAtRoot = true

						break
					}
				}
			}

			if isDefinedAtRoot {
				continue
			}

			s.diagBuf = append(s.diagBuf, Diagnostic{
				Range:    getNodeRange(doc.Tree, defID),
				Severity: SeverityWarning,
				Code:     "implicit-global",
				Message:  "Implicit global creation '" + ast.String(identBytes) + "'. Did you forget the 'local' keyword?",
			})
		}
	}

	// 4. Shadowing & Unused Variables
	if s.DiagShadowing || s.DiagShadowingLoopVar || s.DiagUnusedLocal || s.DiagUnusedFunction || s.DiagUnusedParameter || s.DiagUnusedLoopVar {
		actualReads := doc.ActualReads

		for _, defID := range doc.Resolver.LocalDefs {
			node := doc.Tree.Nodes[defID]
			if node.Start >= node.End || node.End > uint32(len(doc.Source())) {
				continue
			}

			nameBytes := doc.Source()[node.Start:node.End]
			isIgnoredVar := len(nameBytes) > 0 && nameBytes[0] == '_'

			r := getNodeRange(doc.Tree, defID)

			if actualReads[defID] > 0 && isIgnoredVar && s.DiagUsedIgnoredVar {
				s.diagBuf = append(s.diagBuf, Diagnostic{
					Range:    r,
					Severity: SeverityWarning,
					Code:     "used-ignored-var",
					Message:  "Variable '" + ast.String(nameBytes) + "' is used but its name starts with '_' (conventionally reserved for unused variables).",
					Data:     float64(defID),
				})
			}

			if isIgnoredVar {
				continue
			}

			if actualReads[defID] == 0 {
				if ast.Attr(doc.Tree.Nodes[defID].Extra) == ast.AttrClose {
					continue
				}

				category := "local"
				code := "unused-local"

				parentID := doc.Tree.Nodes[defID].Parent

				if parentID != ast.InvalidNode {
					parentNode := doc.Tree.Nodes[parentID]

					switch parentNode.Kind {
					case ast.KindFunctionExpr:
						category = "parameter"
						code = "unused-parameter"
					case ast.KindForNum:
						category = "loop variable"
						code = "unused-loop-var"
					case ast.KindLocalFunction:
						category = "function"
						code = "unused-function"
					case ast.KindNameList:
						grandParentID := parentNode.Parent
						if grandParentID != ast.InvalidNode && doc.Tree.Nodes[grandParentID].Kind == ast.KindForIn {
							category = "loop variable"
							code = "unused-loop-var"
						}
					}
				}

				var (
					msg          string
					shouldReport bool
				)

				if bytes.Equal(nameBytes, []byte("...")) {
					category = "parameter"
					msg = "Unused vararg '...'. Remove it from the parameter list if it is not needed."
					code = "unused-vararg"
				} else {
					msg = "Unused " + category + " '" + ast.String(nameBytes) + "'."

					if category == "parameter" || category == "loop variable" {
						msg += " Prefix with '_' to ignore."
					} else {
						msg += " Prefix with '_' to ignore or remove it."
					}
				}

				switch category {
				case "local":
					shouldReport = s.DiagUnusedLocal
				case "function":
					shouldReport = s.DiagUnusedFunction
				case "parameter":
					shouldReport = s.DiagUnusedParameter
				case "loop variable":
					shouldReport = s.DiagUnusedLoopVar
				}

				if shouldReport {
					s.diagBuf = append(s.diagBuf, Diagnostic{
						Range:    r,
						Severity: SeverityWarning,
						Code:     code,
						Tags:     []DiagnosticTag{Unnecessary},
						Message:  msg,
						Data:     float64(defID),
					})
				}
			}

			isLoopVar := isLoopVariable(doc.Tree, defID)

			shouldReportShadow := s.DiagShadowing
			if isLoopVar {
				shouldReportShadow = s.DiagShadowingLoopVar
			}

			if shouldReportShadow {
				s.checkGlobalShadowing(uri, nameBytes, isLoopVar, r, canSee)
			}
		}
	}

	// 5. Shadowing Outer Locals
	if s.DiagShadowing || s.DiagShadowingLoopVar {
		for _, pair := range doc.Resolver.ShadowedOuter {
			isLoopVar := isLoopVariable(doc.Tree, pair.Shadowing)

			if !s.DiagShadowing && !isLoopVar {
				continue
			}

			if !s.DiagShadowingLoopVar && isLoopVar {
				continue
			}

			node := doc.Tree.Nodes[pair.Shadowing]
			nameBytes := doc.Source()[node.Start:node.End]
			nameStr := ast.String(nameBytes)

			var related []DiagnosticRelatedInformation

			related = append(related, DiagnosticRelatedInformation{
				Location: Location{
					URI:   uri,
					Range: getNodeRange(doc.Tree, pair.Shadowed),
				},
				Message: "Outer local '" + nameStr + "' defined here",
			})

			varType := "Local"

			if isLoopVar {
				varType = "Loop"
			}

			s.diagBuf = append(s.diagBuf, Diagnostic{
				Range:              getNodeRange(doc.Tree, pair.Shadowing),
				Severity:           SeverityWarning,
				Code:               "shadow-outer",
				Message:            varType + " variable '" + nameStr + "' shadows a variable from an outer scope.",
				RelatedInformation: related,
			})
		}
	}

	// 6. Deprecated
	if s.DiagDeprecated {
		if s.depCache == nil {
			s.depCache = make(map[ast.NodeID]DepInfo)
		} else {
			clear(s.depCache)
		}

		checkDep := func(d *Document, id ast.NodeID) DepInfo {
			if info, ok := s.depCache[id]; ok && d == doc {
				return info
			}

			isDep, msg := d.HasDeprecatedTag(id)

			info := DepInfo{isDep, msg}

			if d == doc {
				s.depCache[id] = info
			}

			return info
		}

		// Check all resolved local references and locally resolved fields
		for i, defID := range doc.Resolver.References {
			if defID != ast.InvalidNode && defID != ast.NodeID(i) {
				if doc.Tree.Nodes[i].Kind != ast.KindIdent {
					continue
				}

				info := checkDep(doc, defID)
				if info.IsDep {
					identBytes := doc.Source()[doc.Tree.Nodes[i].Start:doc.Tree.Nodes[i].End]
					diagMsg := fmt.Sprintf("Use of deprecated symbol '%s'", ast.String(identBytes))

					if info.Msg != "" {
						diagMsg += ": " + info.Msg
					} else {
						diagMsg += "."
					}

					s.diagBuf = append(s.diagBuf, Diagnostic{
						Range:    getNodeRange(doc.Tree, ast.NodeID(i)),
						Severity: SeverityHint,
						Code:     "deprecated",
						Tags:     []DiagnosticTag{Deprecated},
						Message:  diagMsg,
					})
				}
			}
		}

		// Check unresolved global references
		for _, refID := range doc.Resolver.GlobalRefs {
			identBytes := doc.Source()[doc.Tree.Nodes[refID].Start:doc.Tree.Nodes[refID].End]
			hash := ast.HashBytes(identBytes)

			if syms, ok := s.getGlobalSymbols(doc, 0, hash); ok && len(syms) > 0 && syms[0].NodeID != ast.InvalidNode {
				sym := syms[0]
				if sym.IsDeprecated {
					diagMsg := fmt.Sprintf("Use of deprecated symbol '%s'", ast.String(identBytes))

					if sym.DeprecatedMsg != "" {
						diagMsg += ": " + sym.DeprecatedMsg
					} else {
						diagMsg += "."
					}

					s.diagBuf = append(s.diagBuf, Diagnostic{
						Range:    getNodeRange(doc.Tree, refID),
						Severity: SeverityHint,
						Code:     "deprecated",
						Tags:     []DiagnosticTag{Deprecated},
						Message:  diagMsg,
					})
				}
			}
		}

		// Check unresolved global field accesses
		for _, pf := range doc.Resolver.PendingFields {
			if doc.referenceAt(pf.PropNodeID) == ast.InvalidNode && pf.ReceiverHash != 0 {
				if syms, ok := s.getGlobalSymbols(doc, pf.ReceiverHash, pf.PropHash); ok && len(syms) > 0 && syms[0].NodeID != ast.InvalidNode {
					sym := syms[0]
					if sym.IsDeprecated {
						identBytes := doc.Source()[doc.Tree.Nodes[pf.PropNodeID].Start:doc.Tree.Nodes[pf.PropNodeID].End]
						diagMsg := fmt.Sprintf("Use of deprecated symbol '%s'", ast.String(identBytes))

						if sym.DeprecatedMsg != "" {
							diagMsg += ": " + sym.DeprecatedMsg
						} else {
							diagMsg += "."
						}

						s.diagBuf = append(s.diagBuf, Diagnostic{
							Range:    getNodeRange(doc.Tree, pf.PropNodeID),
							Severity: SeverityHint,
							Code:     "deprecated",
							Tags:     []DiagnosticTag{Deprecated},
							Message:  diagMsg,
						})
					}
				}
			}
		}
	}

	// 7. Banned Symbols
	if len(s.BannedSymbols) > 0 {
		for _, refID := range doc.Resolver.GlobalRefs {
			node := doc.Tree.Nodes[refID]
			if node.Start == node.End {
				continue
			}

			name := ast.String(doc.Source()[node.Start:node.End])
			if reason, ok := s.BannedSymbols[name]; ok {
				msg := "Usage of banned symbol '" + name + "'."
				if reason != "" {
					msg += " Reason: " + reason
				}

				s.diagBuf = append(s.diagBuf, Diagnostic{
					Range:    getNodeRange(doc.Tree, refID),
					Severity: SeverityWarning,
					Code:     "banned-symbol",
					Message:  msg,
				})
			}
		}

		for _, pf := range doc.Resolver.PendingFields {
			propName := ast.String(doc.Source()[doc.Tree.Nodes[pf.PropNodeID].Start:doc.Tree.Nodes[pf.PropNodeID].End])
			fullName := string(pf.ReceiverName) + "." + propName

			if reason, ok := s.BannedSymbols[fullName]; ok {
				msg := "Usage of banned symbol '" + fullName + "'."
				if reason != "" {
					msg += " Reason: " + reason
				}

				s.diagBuf = append(s.diagBuf, Diagnostic{
					Range:    getNodeRange(doc.Tree, pf.PropNodeID),
					Severity: SeverityWarning,
					Code:     "banned-symbol",
					Message:  msg,
				})
			}
		}
	}

	// 8. Syntax, Correctness, Unreachable Code & Ambiguous Returns
	for i := 1; i < len(doc.Tree.Nodes); i++ {
		nodeID := ast.NodeID(i)
		node := doc.Tree.Nodes[nodeID]

		switch node.Kind {
		case ast.KindReturn:
			if s.DiagAmbiguousReturns && node.Left != ast.InvalidNode {
				exprList := doc.Tree.Nodes[node.Left]
				if exprList.Count > 0 {
					firstExprID := doc.Tree.ExtraList[exprList.Extra]
					firstExprNode := doc.Tree.Nodes[firstExprID]

					gap := doc.Source()[node.Start:firstExprNode.Start]

					if bytes.IndexByte(gap, '\n') != -1 {
						lastExprID := doc.Tree.ExtraList[exprList.Extra+uint32(exprList.Count-1)]

						s.diagBuf = append(s.diagBuf, Diagnostic{
							Range:    getRange(doc.Tree, firstExprNode.Start, doc.Tree.Nodes[lastExprID].End),
							Severity: SeverityWarning,
							Code:     "ambiguous-return",
							Message:  "Ambiguous return: expression on the next line is executed as the return value. Use 'return;' to separate statements.",
							Data:     float64(i),
						})
					}
				}
			}

			if s.DiagRedundantReturn && (node.Left == ast.InvalidNode || doc.Tree.Nodes[node.Left].Count == 0) {
				parentID := node.Parent
				if parentID != ast.InvalidNode {
					parentNode := doc.Tree.Nodes[parentID]
					if parentNode.Kind == ast.KindBlock && parentNode.Count > 0 && doc.Tree.ExtraList[parentNode.Extra+uint32(parentNode.Count-1)] == nodeID {
						grandParentID := parentNode.Parent
						if grandParentID != ast.InvalidNode {
							grandParentNode := doc.Tree.Nodes[grandParentID]
							if grandParentNode.Kind == ast.KindFunctionExpr || grandParentNode.Kind == ast.KindFile {
								s.diagBuf = append(s.diagBuf, Diagnostic{
									Range:    getNodeRange(doc.Tree, nodeID),
									Severity: SeverityWarning,
									Code:     "redundant-return",
									Tags:     []DiagnosticTag{Unnecessary},
									Message:  "Redundant return statement. The function will exit here anyway.",
									Data:     float64(nodeID),
								})
							}
						}
					}
				}
			}
		case ast.KindBlock, ast.KindFile:
			if s.DiagUnreachableCode {
				var terminalFound bool

				for j := range node.Count {
					stmtID := doc.Tree.ExtraList[node.Extra+uint32(j)]

					if terminalFound {
						lastStmtID := doc.Tree.ExtraList[node.Extra+uint32(node.Count-1)]

						s.diagBuf = append(s.diagBuf, Diagnostic{
							Range:    getRange(doc.Tree, doc.Tree.Nodes[stmtID].Start, doc.Tree.Nodes[lastStmtID].End),
							Severity: SeverityWarning,
							Code:     "unreachable-code",
							Tags:     []DiagnosticTag{Unnecessary},
							Message:  "Unreachable code detected.",
							Data:     float64(stmtID),
						})

						break
					}

					if isTerminal(doc, stmtID) {
						terminalFound = true
					}
				}
			}

			if s.DiagEmptyBlock && node.Kind == ast.KindBlock && node.Count == 0 {
				if node.Parent != ast.InvalidNode && doc.Tree.Nodes[node.Parent].Kind != ast.KindFile {
					parentNode := doc.Tree.Nodes[node.Parent]

					var hasComment bool

					for _, c := range doc.Tree.Comments {
						if c.Start >= parentNode.Start && c.End <= parentNode.End {
							hasComment = true

							break
						}
					}

					if hasComment {
						continue
					}

					var data any

					if parentNode.Kind == ast.KindDo {
						data = float64(node.Parent)
					}

					s.diagBuf = append(s.diagBuf, Diagnostic{
						Range:    getNodeRange(doc.Tree, nodeID),
						Severity: SeverityHint,
						Code:     "empty-block",
						Tags:     []DiagnosticTag{Unnecessary},
						Message:  "This block is empty.",
						Data:     data,
					})
				}
			}
		case ast.KindAssign:
			if s.DiagLoopVarMutation {
				lhsList := doc.Tree.Nodes[node.Left]

				for j := uint32(0); j < lhsList.Count; j++ {
					lhsID := doc.Tree.ExtraList[lhsList.Extra+uint32(j)]
					if doc.Tree.Nodes[lhsID].Kind == ast.KindIdent {
						defID := doc.referenceAt(lhsID)
						if isLoopVariable(doc.Tree, defID) {
							s.diagBuf = append(s.diagBuf, Diagnostic{
								Range:    getNodeRange(doc.Tree, lhsID),
								Severity: SeverityWarning,
								Code:     "loop-var-mutation",
								Message:  "Mutation of a loop variable. This can lead to unexpected behavior.",
							})
						}
					}
				}
			}

			if s.DiagSelfAssignment {
				lhsList := doc.Tree.Nodes[node.Left]
				if node.Right != ast.InvalidNode {
					rhsList := doc.Tree.Nodes[node.Right]

					maxCheck := min(rhsList.Count, lhsList.Count)

					for j := range maxCheck {
						lID := doc.Tree.ExtraList[lhsList.Extra+uint32(j)]
						rID := doc.Tree.ExtraList[rhsList.Extra+uint32(j)]

						lSource := doc.Source()[doc.Tree.Nodes[lID].Start:doc.Tree.Nodes[lID].End]
						rSource := doc.Source()[doc.Tree.Nodes[rID].Start:doc.Tree.Nodes[rID].End]

						if bytes.Equal(lSource, rSource) {
							s.diagBuf = append(s.diagBuf, Diagnostic{
								Range:    getRange(doc.Tree, doc.Tree.Nodes[lID].Start, doc.Tree.Nodes[rID].End),
								Severity: SeverityWarning,
								Code:     "self-assignment",
								Tags:     []DiagnosticTag{Unnecessary},
								Message:  fmt.Sprintf("Assigning variable '%s' to itself.", ast.String(lSource)),
								Data:     float64(nodeID),
							})
						}
					}
				}
			}

			fallthrough
		case ast.KindLocalAssign:
			if s.DiagUnbalancedAssignment || s.DiagRedundantValue {
				lhsList := doc.Tree.Nodes[node.Left]
				if node.Right != ast.InvalidNode {
					rhsList := doc.Tree.Nodes[node.Right]

					if lhsList.Count != rhsList.Count && rhsList.Count > 0 {
						lastRhsID := doc.Tree.ExtraList[rhsList.Extra+uint32(rhsList.Count-1)]
						lastRhsNode := doc.Tree.Nodes[lastRhsID]

						isDynamic := lastRhsNode.Kind == ast.KindCallExpr || lastRhsNode.Kind == ast.KindMethodCall || lastRhsNode.Kind == ast.KindVararg

						if !isDynamic || rhsList.Count > lhsList.Count {
							if rhsList.Count > lhsList.Count && s.DiagRedundantValue {
								var startOff uint32

								firstRedundantID := doc.Tree.ExtraList[rhsList.Extra+uint32(lhsList.Count)]

								if lhsList.Count > 0 {
									prevRhsID := doc.Tree.ExtraList[rhsList.Extra+uint32(lhsList.Count-1)]
									startOff = s.findCommaBefore(doc.Source(), doc.Tree.Nodes[firstRedundantID].Start, doc.Tree.Nodes[prevRhsID].End)
								} else {
									startOff = doc.Tree.Nodes[firstRedundantID].Start
								}

								s.diagBuf = append(s.diagBuf, Diagnostic{
									Range:    getRange(doc.Tree, startOff, lastRhsNode.End),
									Severity: SeverityWarning,
									Code:     "redundant-value",
									Tags:     []DiagnosticTag{Unnecessary},
									Message:  "Assigning more values than variables; excess values will be discarded.",
									Data:     float64(nodeID),
								})
							} else if lhsList.Count > rhsList.Count && s.DiagUnbalancedAssignment && !isDynamic {
								firstUnbalancedID := doc.Tree.ExtraList[lhsList.Extra+uint32(rhsList.Count)]
								lastLhsID := doc.Tree.ExtraList[lhsList.Extra+uint32(lhsList.Count-1)]

								s.diagBuf = append(s.diagBuf, Diagnostic{
									Range:    getRange(doc.Tree, doc.Tree.Nodes[firstUnbalancedID].Start, doc.Tree.Nodes[lastLhsID].End),
									Severity: SeverityWarning,
									Code:     "unbalanced-assignment",
									Message:  "Assigning fewer values than variables; these variables will be initialized to nil.",
								})
							}
						}
					}
				}
			}
		case ast.KindVararg:
			if s.DiagIncorrectVararg {
				parentID := node.Parent
				if parentID != ast.InvalidNode && doc.Tree.Nodes[parentID].Kind != ast.KindFunctionExpr {
					var (
						isVarargFunc bool
						foundFunc    bool
					)

					curr := parentID

					for curr != ast.InvalidNode {
						currNode := doc.Tree.Nodes[curr]
						if currNode.Kind == ast.KindFunctionExpr {
							foundFunc = true

							if currNode.Count > 0 {
								lastParamID := doc.Tree.ExtraList[currNode.Extra+uint32(currNode.Count-1)]
								if doc.Tree.Nodes[lastParamID].Kind == ast.KindVararg {
									isVarargFunc = true
								}
							}

							break
						} else if currNode.Kind == ast.KindFile {
							foundFunc = true
							isVarargFunc = true

							break
						}

						curr = currNode.Parent
					}

					if foundFunc && !isVarargFunc {
						s.diagBuf = append(s.diagBuf, Diagnostic{
							Range:    getNodeRange(doc.Tree, nodeID),
							Severity: SeverityError,
							Code:     "incorrect-vararg",
							Message:  "Cannot use '...' outside a vararg function.",
						})
					}
				}
			}
		case ast.KindTableExpr:
			if s.DiagDuplicateField {
				if s.seenKeysBuf == nil {
					s.seenKeysBuf = make(map[uint64]ast.NodeID)
				} else {
					clear(s.seenKeysBuf)
				}

				seenKeys := s.seenKeysBuf

				for j := uint32(0); j < node.Count; j++ {
					fieldID := doc.Tree.ExtraList[node.Extra+uint32(j)]
					fieldNode := doc.Tree.Nodes[fieldID]

					if fieldNode.Kind == ast.KindRecordField {
						keyNode := doc.Tree.Nodes[fieldNode.Left]
						if keyNode.Kind == ast.KindIdent {
							keyBytes := doc.Source()[keyNode.Start:keyNode.End]
							hash := ast.HashBytes(keyBytes)

							if prevID, exists := seenKeys[hash]; exists {
								s.diagBuf = append(s.diagBuf, Diagnostic{
									Range:    getNodeRange(doc.Tree, fieldNode.Left),
									Severity: SeverityWarning,
									Code:     "duplicate-field",
									Message:  "Duplicate field '" + ast.String(keyBytes) + "' in table.",
									RelatedInformation: []DiagnosticRelatedInformation{
										{
											Location: Location{URI: uri, Range: getNodeRange(doc.Tree, prevID)},
											Message:  "Previously defined here",
										},
									},
								})
							} else {
								seenKeys[hash] = fieldNode.Left
							}
						}
					}
				}
			}
		case ast.KindIf:
			var foundTruthy bool

			if res, ok := doc.evalNode(node.Left, 0); ok {
				isTruthy := res.kind != ast.KindFalse && res.kind != ast.KindNil
				if isTruthy {
					foundTruthy = true

					if s.DiagConstantCondition {
						s.diagBuf = append(s.diagBuf, Diagnostic{
							Range:    getNodeRange(doc.Tree, node.Left),
							Severity: SeverityWarning,
							Code:     "constant-condition",
							Message:  "This condition is always true.",
						})
					}
				} else {
					if s.DiagConstantCondition {
						s.diagBuf = append(s.diagBuf, Diagnostic{
							Range:    getNodeRange(doc.Tree, node.Left),
							Severity: SeverityWarning,
							Code:     "constant-condition",
							Message:  "This condition is always false.",
						})
					}

					if s.DiagUnreachableElse {
						s.diagBuf = append(s.diagBuf, Diagnostic{
							Range:    getNodeRange(doc.Tree, node.Right),
							Severity: SeverityWarning,
							Code:     "unreachable-branch",
							Tags:     []DiagnosticTag{Unnecessary},
							Message:  "This branch is unreachable because the condition is always falsy.",
						})
					}
				}
			}

			if s.DiagUnreachableElse || s.DiagConstantCondition {
				for j := uint32(0); j < node.Count; j++ {
					if node.Extra+uint32(j) >= uint32(len(doc.Tree.ExtraList)) {
						continue
					}

					childID := doc.Tree.ExtraList[node.Extra+uint32(j)]
					if int(childID) >= len(doc.Tree.Nodes) {
						continue
					}

					childNode := doc.Tree.Nodes[childID]

					if foundTruthy {
						if s.DiagUnreachableElse {
							s.diagBuf = append(s.diagBuf, Diagnostic{
								Range:    getNodeRange(doc.Tree, childID),
								Severity: SeverityWarning,
								Code:     "unreachable-branch",
								Tags:     []DiagnosticTag{Unnecessary},
								Message:  "This branch is unreachable because a previous condition is always truthy.",
							})
						}

						continue
					}

					if childNode.Kind == ast.KindElseIf {
						if res, ok := doc.evalNode(childNode.Left, 0); ok {
							isTruthy := res.kind != ast.KindFalse && res.kind != ast.KindNil
							if isTruthy {
								foundTruthy = true

								if s.DiagConstantCondition {
									s.diagBuf = append(s.diagBuf, Diagnostic{
										Range:    getNodeRange(doc.Tree, childNode.Left),
										Severity: SeverityWarning,
										Code:     "constant-condition",
										Message:  "This condition is always true.",
									})
								}
							} else {
								if s.DiagConstantCondition {
									s.diagBuf = append(s.diagBuf, Diagnostic{
										Range:    getNodeRange(doc.Tree, childNode.Left),
										Severity: SeverityWarning,
										Code:     "constant-condition",
										Message:  "This condition is always false.",
									})
								}

								if s.DiagUnreachableElse {
									s.diagBuf = append(s.diagBuf, Diagnostic{
										Range:    getNodeRange(doc.Tree, childNode.Right),
										Severity: SeverityWarning,
										Code:     "unreachable-branch",
										Tags:     []DiagnosticTag{Unnecessary},
										Message:  "This branch is unreachable because the condition is always falsy.",
									})
								}
							}
						}
					}
				}
			}
		case ast.KindCallExpr, ast.KindMethodCall:
			if s.DiagFiveMEventPayload {
				s.diagBuf = append(s.diagBuf, s.fiveMCallbackArgumentDiagnostics(doc, node)...)
				s.diagBuf = append(s.diagBuf, s.fiveMEventPayloadTypeDiagnostics(doc, nodeID)...)
			}
			if s.DiagTypeCheck {
				var funcID ast.NodeID

				if node.Kind == ast.KindMethodCall {
					funcID = node.Left
				} else {
					funcID = node.Left
				}

				switch node.Kind {
				case ast.KindCallExpr:
					t := doc.InferType(funcID)
					if t.Basics != TypeUnknown && t.CustomName == "" && t.Basics&(TypeFunction|TypeAny|TypeTable|TypeUserdata) == 0 {
						s.diagBuf = append(s.diagBuf, Diagnostic{
							Range:    getNodeRange(doc.Tree, funcID),
							Severity: SeverityWarning,
							Code:     "call-non-function",
							Message:  fmt.Sprintf("Attempt to call a non-function value (inferred type: %s).", t.Format()),
						})
					}
				case ast.KindMethodCall:
					t := doc.InferType(funcID)
					if t.Basics != TypeUnknown && t.CustomName == "" && t.Basics&(TypeTable|TypeAny|TypeString|TypeUserdata) == 0 {
						s.diagBuf = append(s.diagBuf, Diagnostic{
							Range:    getNodeRange(doc.Tree, funcID),
							Severity: SeverityWarning,
							Code:     "index-non-table",
							Message:  fmt.Sprintf("Attempt to index a non-table value (inferred type: %s).", t.Format()),
						})
					}
				}
			}

			// Calls without arguments cannot have redundant arguments. Avoid resolving
			// their callee, which can recursively infer long member-call chains.
			if s.DiagRedundantParameter && node.Count > 0 {
				var funcIdentID ast.NodeID

				if node.Kind == ast.KindMethodCall {
					funcIdentID = node.Right
				} else {
					funcIdentID = node.Left
					if int(funcIdentID) < len(doc.Tree.Nodes) && doc.Tree.Nodes[funcIdentID].Kind == ast.KindMemberExpr {
						funcIdentID = doc.Tree.Nodes[funcIdentID].Right
					}
				}

				if funcIdentID != ast.InvalidNode && int(funcIdentID) < len(doc.Tree.Nodes) {
					ctx := s.resolveSymbolNode(uri, doc, funcIdentID)
					if ctx != nil {
						var defs []GlobalSymbol

						if len(ctx.GlobalDefs) > 0 {
							defs = ctx.GlobalDefs
						} else if ctx.TargetDefID != ast.InvalidNode {
							defs = []GlobalSymbol{{URI: ctx.TargetURI, NodeID: ctx.TargetDefID}}
						}

						var (
							matchedAny           bool
							maxExpectedArgs      int
							maxExpectedArgsFound bool
						)

						for _, def := range defs {
							tDoc := s.Documents[def.URI]
							if tDoc == nil {
								continue
							}

							valID := tDoc.getAssignedValue(def.NodeID)
							if valID != ast.InvalidNode && int(valID) < len(tDoc.Tree.Nodes) && tDoc.Tree.Nodes[valID].Kind == ast.KindFunctionExpr {
								funcNode := tDoc.Tree.Nodes[valID]

								var (
									hasVararg    bool
									expectedArgs int
								)

								paramOffset := getImplicitSelfOffset(ctx, node, tDoc, def.NodeID)

								if funcNode.Count > 0 {
									lastParamID := tDoc.Tree.ExtraList[funcNode.Extra+uint32(funcNode.Count-1)]
									if tDoc.Tree.Nodes[lastParamID].Kind == ast.KindVararg {
										hasVararg = true
									}

									expectedArgs = max(int(funcNode.Count)-paramOffset, 0)
								} else {
									luadoc := tDoc.GetLuaDoc(def.NodeID)
									if luadoc != nil && len(luadoc.Params) > 0 {
										for _, p := range luadoc.Params {
											if p.Name == "..." {
												hasVararg = true

												break
											}
										}

										expectedArgs = max(len(luadoc.Params)-paramOffset, 0)
									}
								}

								if hasVararg {
									matchedAny = true

									break
								}

								if int(node.Count) <= expectedArgs {
									matchedAny = true

									break
								}

								if !maxExpectedArgsFound || expectedArgs > maxExpectedArgs {
									maxExpectedArgs = expectedArgs
									maxExpectedArgsFound = true
								}
							}
						}

						if !matchedAny && maxExpectedArgsFound {
							expectedArgs := maxExpectedArgs
							if int(node.Count) > expectedArgs {
								firstRedundantID := doc.Tree.ExtraList[node.Extra+uint32(expectedArgs)]
								lastArgID := doc.Tree.ExtraList[node.Extra+uint32(node.Count-1)]

								var limit uint32

								if expectedArgs > 0 {
									limit = doc.Tree.Nodes[doc.Tree.ExtraList[node.Extra+uint32(expectedArgs-1)]].End
								} else {
									limit = doc.Tree.Nodes[node.Left].End
								}

								startOff := s.findCommaBefore(doc.Source(), doc.Tree.Nodes[firstRedundantID].Start, limit)

								s.diagBuf = append(s.diagBuf, Diagnostic{
									Range:    getRange(doc.Tree, startOff, doc.Tree.Nodes[lastArgID].End),
									Severity: SeverityWarning,
									Code:     "redundant-parameter",
									Tags:     []DiagnosticTag{Unnecessary},
									Message:  fmt.Sprintf("Function expects %d argument(s), but got %d. Excess arguments will be ignored.", expectedArgs, node.Count),
									Data:     float64(nodeID),
								})
							}
						}
					}
				}
			}

			if s.DiagFormatString {
				var (
					isFormatCall     bool
					formatStringNode ast.NodeID
					numArgsProvided  int
				)

				switch node.Kind {
				case ast.KindCallExpr:
					if int(node.Left) < len(doc.Tree.Nodes) {
						leftNode := doc.Tree.Nodes[node.Left]
						if leftNode.Kind == ast.KindMemberExpr {
							recID := leftNode.Left
							propID := leftNode.Right
							if int(recID) < len(doc.Tree.Nodes) && int(propID) < len(doc.Tree.Nodes) {
								recNode := doc.Tree.Nodes[recID]
								propNode := doc.Tree.Nodes[propID]

								if recNode.Start <= recNode.End && recNode.End <= uint32(len(doc.Source())) &&
									propNode.Start <= propNode.End && propNode.End <= uint32(len(doc.Source())) {

									recBytes := doc.Source()[recNode.Start:recNode.End]
									propBytes := doc.Source()[propNode.Start:propNode.End]

									if bytes.Equal(recBytes, []byte("string")) && bytes.Equal(propBytes, []byte("format")) {
										isFormatCall = true

										if node.Count > 0 {
											formatStringNode = doc.Tree.ExtraList[node.Extra]
											numArgsProvided = int(node.Count) - 1
										}
									}
								}
							}
						}
					}
				case ast.KindMethodCall:
					if int(node.Left) < len(doc.Tree.Nodes) && int(node.Right) < len(doc.Tree.Nodes) {
						recNode := doc.Tree.Nodes[node.Left]
						propNode := doc.Tree.Nodes[node.Right]

						if propNode.Start <= propNode.End && propNode.End <= uint32(len(doc.Source())) {
							propBytes := doc.Source()[propNode.Start:propNode.End]

							if recNode.Kind == ast.KindString && bytes.Equal(propBytes, []byte("format")) {
								isFormatCall = true

								formatStringNode = node.Left
								numArgsProvided = int(node.Count)
							}
						}
					}
				}

				if isFormatCall && formatStringNode != ast.InvalidNode && int(formatStringNode) < len(doc.Tree.Nodes) {
					fmtNode := doc.Tree.Nodes[formatStringNode]
					if fmtNode.Kind == ast.KindString && fmtNode.Start <= fmtNode.End && fmtNode.End <= uint32(len(doc.Source())) {
						var hasDynamicArgs bool

						for j := uint32(0); j < node.Count; j++ {
							if node.Extra+uint32(j) >= uint32(len(doc.Tree.ExtraList)) {
								continue
							}

							argID := doc.Tree.ExtraList[node.Extra+uint32(j)]
							if int(argID) < len(doc.Tree.Nodes) {
								argKind := doc.Tree.Nodes[argID].Kind
								if argKind == ast.KindVararg || argKind == ast.KindCallExpr || argKind == ast.KindMethodCall {
									hasDynamicArgs = true

									break
								}
							}
						}

						if !hasDynamicArgs {
							fmtBytes := doc.Source()[fmtNode.Start:fmtNode.End]

							var (
								expectedArgs int
								inSpecifier  bool
							)

							for j := range fmtBytes {
								c := fmtBytes[j]

								if !inSpecifier {
									if c == '%' {
										inSpecifier = true
									}
								} else {
									if c == '%' {
										inSpecifier = false // %% escaped
									} else if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
										expectedArgs++

										inSpecifier = false
									}
								}
							}

							if expectedArgs != numArgsProvided {
								msg := fmt.Sprintf("Format string expects %d argument(s), but got %d.", expectedArgs, numArgsProvided)

								s.diagBuf = append(s.diagBuf, Diagnostic{
									Range:    getNodeRange(doc.Tree, nodeID),
									Severity: SeverityWarning,
									Code:     "format-string",
									Message:  msg,
								})
							}
						}
					}
				}
			}

		case ast.KindMemberExpr, ast.KindIndexExpr:
			if s.DiagTypeCheck {
				t := doc.InferType(node.Left)
				if t.Basics != TypeUnknown && t.CustomName == "" && t.Basics&(TypeTable|TypeAny|TypeString|TypeUserdata) == 0 {
					s.diagBuf = append(s.diagBuf, Diagnostic{
						Range:    getNodeRange(doc.Tree, node.Left),
						Severity: SeverityWarning,
						Code:     "index-non-table",
						Message:  fmt.Sprintf("Attempt to index a non-table value (inferred type: %s).", t.Format()),
					})
				}
			}
		}
	}

	// 9. Duplicate Locals
	if s.DiagDuplicateLocal {
		for _, defID := range doc.Resolver.DuplicateLocals {
			node := doc.Tree.Nodes[defID]
			nameBytes := doc.Source()[node.Start:node.End]

			s.diagBuf = append(s.diagBuf, Diagnostic{
				Range:    getNodeRange(doc.Tree, defID),
				Severity: SeverityWarning,
				Code:     "duplicate-local",
				Message:  fmt.Sprintf("Local variable '%s' is already defined in the current scope.", ast.String(nameBytes)),
			})
		}
	}

	applyDiagnosticSuppression()

	if s.diagBuf == nil {
		s.diagBuf = make([]Diagnostic, 0)
	}

	emitDiagnostics(s.diagBuf)
}

func (s *Server) isDiagnosticDisabled(doc *Document, line uint32, code string) bool {
	if doc.DiagPragmas.FileDisabled["*"] || doc.DiagPragmas.FileDisabled[code] {
		return true
	}

	if rules, ok := doc.DiagPragmas.LineDisabled[line]; ok {
		if rules["*"] || rules[code] {
			return true
		}
	}

	return false
}

func (s *Server) isActualRead(doc *Document, refID ast.NodeID) bool {
	curr := refID

	for curr != ast.InvalidNode && int(curr) < len(doc.Tree.Nodes) {
		parentID := doc.Tree.Nodes[curr].Parent
		if parentID == ast.InvalidNode || int(parentID) >= len(doc.Tree.Nodes) {
			return true
		}

		parentNode := doc.Tree.Nodes[parentID]

		switch parentNode.Kind {
		case ast.KindMemberExpr, ast.KindMethodName, ast.KindIndexExpr:
			if parentNode.Left != curr {
				return true
			}

			if isLHSOfAssignment(doc, parentID) {
				return true
			}

			curr = parentID
		case ast.KindLocalAssign, ast.KindAssign:
			if parentNode.Left == curr {
				return false
			}

			return true
		case ast.KindExprList, ast.KindNameList:
			if parentNode.Kind == ast.KindExprList {
				grandParentID := parentNode.Parent
				if grandParentID != ast.InvalidNode && int(grandParentID) < len(doc.Tree.Nodes) {
					grandParentNode := doc.Tree.Nodes[grandParentID]
					if (grandParentNode.Kind == ast.KindAssign || grandParentNode.Kind == ast.KindLocalAssign) && grandParentNode.Left == parentID {
						return false
					}
				}
			}

			curr = parentID
		case ast.KindParenExpr, ast.KindBinaryExpr, ast.KindUnaryExpr:
			curr = parentID
		default:
			return true
		}
	}

	return true
}

func (s *Server) isGlobalGuarded(doc *Document, refID ast.NodeID, nameBytes []byte) bool {
	// 1. Check if the reference ITSELF is an existence check.
	if s.isDirectExistenceCheck(doc, refID) {
		return true
	}

	// 2. Walk up the AST to see if we are in a branch/RHS guarded by an existence check.
	curr := refID

	for curr != ast.InvalidNode {
		parentID := doc.Tree.Nodes[curr].Parent
		if parentID == ast.InvalidNode {
			break
		}

		parentNode := doc.Tree.Nodes[parentID]

		// Guarded by AND: `VAR and VAR.stuff`
		if parentNode.Kind == ast.KindBinaryExpr && token.Kind(parentNode.Extra) == token.And {
			if parentNode.Right == curr {
				if s.checksForGlobal(doc, parentNode.Left, nameBytes) {
					return true
				}
			}
		}

		// Guarded by IF / ELSEIF: `if VAR then VAR.stuff end`
		if parentNode.Kind == ast.KindIf || parentNode.Kind == ast.KindElseIf {
			if parentNode.Right == curr { // We are in the THEN block
				if s.checksForGlobal(doc, parentNode.Left, nameBytes) {
					return true
				}
			}
		}

		// Guarded by WHILE: `while VAR do VAR.stuff end`
		if parentNode.Kind == ast.KindWhile {
			if parentNode.Right == curr { // We are in the DO block
				if s.checksForGlobal(doc, parentNode.Left, nameBytes) {
					return true
				}
			}
		}

		// Guarded by previous statements in a block: `while not VAR do Wait(0) end; VAR.stuff`
		if parentNode.Kind == ast.KindBlock || parentNode.Kind == ast.KindFile {
			idx := doc.Tree.IndexOfExtra(parentID, curr)

			if idx > 0 {
				if s.isGuardedByPreviousStatements(doc, parentNode, idx, nameBytes) {
					return true
				}
			}
		}

		curr = parentID
	}

	return false
}

func (s *Server) isDirectExistenceCheck(doc *Document, refID ast.NodeID) bool {
	parentID := doc.Tree.Nodes[refID].Parent
	if parentID == ast.InvalidNode {
		return false
	}

	parentNode := doc.Tree.Nodes[parentID]

	if parentNode.Kind == ast.KindParenExpr {
		return s.isDirectExistenceCheck(doc, parentID)
	}

	if (parentNode.Kind == ast.KindIf || parentNode.Kind == ast.KindElseIf || parentNode.Kind == ast.KindWhile) && parentNode.Left == refID {
		return true
	}

	if parentNode.Kind == ast.KindRepeat && parentNode.Right == refID {
		return true
	}

	if parentNode.Kind == ast.KindUnaryExpr && parentNode.Right == refID {
		src := doc.Source()[parentNode.Start:parentNode.End]
		if bytes.HasPrefix(src, []byte("not")) {
			return true
		}
	}

	if parentNode.Kind == ast.KindBinaryExpr {
		op := token.Kind(parentNode.Extra)

		if op == token.And || op == token.Or {
			return true
		}

		if op == token.Eq || op == token.NotEq {
			otherID := parentNode.Right
			if parentNode.Right == refID {
				otherID = parentNode.Left
			}

			if doc.Tree.Nodes[otherID].Kind == ast.KindNil {
				return true
			}
		}
	}

	return false
}

func (s *Server) checksForGlobal(doc *Document, condID ast.NodeID, nameBytes []byte) bool {
	if condID == ast.InvalidNode {
		return false
	}

	node := doc.Tree.Nodes[condID]

	if node.Kind == ast.KindParenExpr {
		return s.checksForGlobal(doc, node.Left, nameBytes)
	}

	if node.Kind == ast.KindIdent {
		src := doc.Source()[node.Start:node.End]
		return bytes.Equal(src, nameBytes)
	}

	if node.Kind == ast.KindBinaryExpr {
		op := token.Kind(node.Extra)

		if op == token.NotEq {
			lNode := doc.Tree.Nodes[node.Left]
			rNode := doc.Tree.Nodes[node.Right]

			if lNode.Kind == ast.KindIdent && rNode.Kind == ast.KindNil {
				return bytes.Equal(doc.Source()[lNode.Start:lNode.End], nameBytes)
			}

			if rNode.Kind == ast.KindIdent && lNode.Kind == ast.KindNil {
				return bytes.Equal(doc.Source()[rNode.Start:rNode.End], nameBytes)
			}
		}

		if op == token.And {
			return s.checksForGlobal(doc, node.Left, nameBytes)
		}
	}

	return false
}

func (s *Server) checksForGlobalNegative(doc *Document, condID ast.NodeID, nameBytes []byte) bool {
	if condID == ast.InvalidNode {
		return false
	}

	node := doc.Tree.Nodes[condID]

	if node.Kind == ast.KindParenExpr {
		return s.checksForGlobalNegative(doc, node.Left, nameBytes)
	}

	if node.Kind == ast.KindUnaryExpr {
		src := doc.Source()[node.Start:node.End]

		if bytes.HasPrefix(src, []byte("not")) {
			return s.checksForGlobal(doc, node.Right, nameBytes)
		}
	}

	if node.Kind == ast.KindBinaryExpr {
		op := token.Kind(node.Extra)

		if op == token.Eq {
			lNode := doc.Tree.Nodes[node.Left]
			rNode := doc.Tree.Nodes[node.Right]

			if lNode.Kind == ast.KindIdent && rNode.Kind == ast.KindNil {
				return bytes.Equal(doc.Source()[lNode.Start:lNode.End], nameBytes)
			}

			if rNode.Kind == ast.KindIdent && lNode.Kind == ast.KindNil {
				return bytes.Equal(doc.Source()[rNode.Start:rNode.End], nameBytes)
			}
		}

		if op == token.Or {
			return s.checksForGlobalNegative(doc, node.Left, nameBytes)
		}
	}

	return false
}

func (s *Server) isSideEffectFree(doc *Document, id ast.NodeID) bool {
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return true
	}

	node := doc.Tree.Nodes[id]

	switch node.Kind {
	case ast.KindNumber, ast.KindString, ast.KindTrue, ast.KindFalse, ast.KindNil, ast.KindIdent, ast.KindVararg, ast.KindFunctionExpr:
		return true
	case ast.KindUnaryExpr:
		return s.isSideEffectFree(doc, node.Right)
	case ast.KindBinaryExpr:
		return s.isSideEffectFree(doc, node.Left) && s.isSideEffectFree(doc, node.Right)
	case ast.KindParenExpr:
		return s.isSideEffectFree(doc, node.Left)
	case ast.KindMemberExpr:
		return s.isSideEffectFree(doc, node.Left)
	case ast.KindIndexExpr:
		return s.isSideEffectFree(doc, node.Left) && s.isSideEffectFree(doc, node.Right)
	case ast.KindExprList:
		for i := uint32(0); i < node.Count; i++ {
			if node.Extra+uint32(i) >= uint32(len(doc.Tree.ExtraList)) || !s.isSideEffectFree(doc, doc.Tree.ExtraList[node.Extra+uint32(i)]) {
				return false
			}
		}

		return true
	case ast.KindTableExpr:
		for i := uint32(0); i < node.Count; i++ {
			if node.Extra+uint32(i) >= uint32(len(doc.Tree.ExtraList)) {
				return false
			}

			fID := doc.Tree.ExtraList[node.Extra+uint32(i)]
			if fID == ast.InvalidNode || int(fID) >= len(doc.Tree.Nodes) {
				return false
			}

			fNode := doc.Tree.Nodes[fID]

			if fNode.Kind == ast.KindRecordField || fNode.Kind == ast.KindIndexField {
				if !s.isSideEffectFree(doc, fNode.Left) || !s.isSideEffectFree(doc, fNode.Right) {
					return false
				}
			} else {
				if !s.isSideEffectFree(doc, fID) {
					return false
				}
			}
		}

		return true
	case ast.KindCallExpr, ast.KindMethodCall:
		var nameBytes []byte

		if node.Kind == ast.KindMethodCall {
			if node.Right != ast.InvalidNode && int(node.Right) < len(doc.Tree.Nodes) {
				nameNode := doc.Tree.Nodes[node.Right]
				if nameNode.Start <= nameNode.End && nameNode.End <= uint32(len(doc.Source())) {
					nameBytes = doc.Source()[nameNode.Start:nameNode.End]
				}
			}
		} else {
			if node.Left != ast.InvalidNode && int(node.Left) < len(doc.Tree.Nodes) {
				leftNode := doc.Tree.Nodes[node.Left]

				if leftNode.Kind == ast.KindIdent {
					if leftNode.Start <= leftNode.End && leftNode.End <= uint32(len(doc.Source())) {
						nameBytes = doc.Source()[leftNode.Start:leftNode.End]
					}
				} else if leftNode.Kind == ast.KindMemberExpr && leftNode.Right != ast.InvalidNode && int(leftNode.Right) < len(doc.Tree.Nodes) {
					if leftNode.Start <= leftNode.End && leftNode.End <= uint32(len(doc.Source())) {
						nameBytes = doc.Source()[leftNode.Start:leftNode.End]
					}
				}
			}
		}

		if len(nameBytes) > 0 {
			if hasPrefixFold(nameBytes, "get") || hasPrefixFold(nameBytes, "is") || hasPrefixFold(nameBytes, "has") || hasPrefixFold(nameBytes, "can") || hasPrefixFold(nameBytes, "unpack") || hasPrefixFold(nameBytes, "math.") || hasPrefixFold(nameBytes, "string.") || hasPrefixFold(nameBytes, "type") || hasPrefixFold(nameBytes, "tostring") || hasPrefixFold(nameBytes, "tonumber") || hasPrefixFold(nameBytes, "pairs") || hasPrefixFold(nameBytes, "ipairs") {
				// Check args
				for i := uint32(0); i < node.Count; i++ {
					if node.Extra+uint32(i) >= uint32(len(doc.Tree.ExtraList)) || !s.isSideEffectFree(doc, doc.Tree.ExtraList[node.Extra+uint32(i)]) {
						return false
					}
				}

				return true
			}
		}

		return false
	}

	return false
}

func (s *Server) isGuardedByPreviousStatements(doc *Document, blockNode ast.Node, currIdx int, nameBytes []byte) bool {
	for i := currIdx - 1; i >= 0; i-- {
		prevStmtID := doc.Tree.ExtraList[blockNode.Extra+uint32(i)]
		prevStmt := doc.Tree.Nodes[prevStmtID]

		// `while not VAR do ... end`
		if prevStmt.Kind == ast.KindWhile {
			if s.checksForGlobalNegative(doc, prevStmt.Left, nameBytes) {
				return true
			}
		}

		// `repeat ... until VAR`
		if prevStmt.Kind == ast.KindRepeat {
			if s.checksForGlobal(doc, prevStmt.Right, nameBytes) {
				return true
			}
		}

		// `if not VAR then return end`
		if prevStmt.Kind == ast.KindIf {
			if s.checksForGlobalNegative(doc, prevStmt.Left, nameBytes) {
				if isTerminal(doc, prevStmt.Right) {
					return true
				}
			}
		}
	}

	return false
}

func (s *Server) checkGlobalShadowing(uri string, nameBytes []byte, isLoopVar bool, r Range, canSee func(*Document) bool) {
	varType := "Local"
	doc := s.Documents[uri]

	if isLoopVar {
		varType = "Loop"
	}

	if s.isKnownGlobal(doc, nameBytes) {
		s.diagBuf = append(s.diagBuf, Diagnostic{
			Range:    r,
			Severity: SeverityWarning,
			Code:     "shadow-global",
			Message:  varType + " variable '" + ast.String(nameBytes) + "' shadows a known global.",
		})
	} else {
		hash := ast.HashBytes(nameBytes)
		key := GlobalKey{ReceiverHash: 0, PropHash: hash}
		resource, scope := s.globalIndexContext(doc)
		var visibleSym *GlobalSymbol

		for _, entry := range s.GlobalIndex.VisibleSymbolsByKey(resource, scope, key) {
			if entry == nil || entry.Key != key {
				continue
			}

			if tgtDoc, ok := s.Documents[entry.URI]; ok && canSee(tgtDoc) {
				sym := globalSymbolFromEntry(entry)
				visibleSym = &sym

				break
			}
		}

		if visibleSym == nil {
			return
		}

		sym := *visibleSym

		var related []DiagnosticRelatedInformation

		if symDoc, ok := s.Documents[sym.URI]; ok {
			var fromFile string

			if sym.URI != uri {
				fromFile = " in " + filepath.Base(symDoc.Path)
			}

			related = append(related, DiagnosticRelatedInformation{
				Location: Location{
					URI:   sym.URI,
					Range: getNodeRange(symDoc.Tree, sym.NodeID),
				},
				Message: fmt.Sprintf("Global '%s' defined here%s", ast.String(nameBytes), fromFile),
			})
		}

		s.diagBuf = append(s.diagBuf, Diagnostic{
			Range:              r,
			Severity:           SeverityWarning,
			Code:               "shadow-global",
			Message:            varType + " variable '" + ast.String(nameBytes) + "' shadows a global definition.",
			RelatedInformation: related,
		})
	}
}

// Research-only constructor. Never pass this view to parser/reset or index it.
func newNUISourceView(src []byte) *ast.Tree {
	lines := make([]uint32, 1, len(src)/30+1)
	for offset := 0; offset < len(src); {
		i := bytes.IndexByte(src[offset:], '\n')
		if i < 0 {
			break
		}
		offset += i + 1
		lines = append(lines, uint32(offset))
	}
	return &ast.Tree{Source: src, LineOffsets: lines, PositionEncoding: "utf-16"}
}

func (s *Server) getRootDef(doc *Document, exprID ast.NodeID) ast.NodeID {
	curr := exprID

	for curr != ast.InvalidNode && int(curr) < len(doc.Tree.Nodes) {
		var breakOut bool

		node := doc.Tree.Nodes[curr]

		switch node.Kind {
		case ast.KindIdent:
			return doc.referenceAt(curr)
		case ast.KindMemberExpr, ast.KindIndexExpr:
			curr = node.Left
		default:
			breakOut = true
		}

		if breakOut {
			break
		}
	}

	return ast.InvalidNode
}

// diagFiveMUnregisteredNetEvent detects TriggerServerEvent/TriggerClientEvent calls
// that do not have a corresponding RegisterNetEvent anywhere in the indexed workspace.
func (s *Server) diagFiveMUnregisteredNetEvent(doc *Document) {
	if !s.DiagFiveMUnregisteredNetEvent {
		return
	}

	profile := s.getDocumentFiveMProfile(doc)
	if !profile.HasResource() {
		return
	}

	// Iterate events in this document
	for _, ev := range doc.FiveMEvents {
		if ev.Kind != FiveMEventTriggerServer && ev.Kind != FiveMEventTriggerClient {
			continue
		}
		if builtin, ok := lookupFiveMBuiltinEvent(ev.Name); ok && builtin.NetworkBuiltin {
			continue
		}

		// Check across all indexed documents for a matching RegisterNetEvent.
		found := false
		for _, d := range s.Documents {
			if d == nil {
				continue
			}

			// Directional network triggers can only resolve to registrations in
			// the receiving runtime. Shared registrations are available to both.
			registrationEnv := s.getDocumentFiveMProfile(d).Env()
			allowed := func() bool {
				switch ev.Kind {
				case FiveMEventTriggerServer:
					return registrationEnv == EnvServer || registrationEnv == EnvShared
				case FiveMEventTriggerClient:
					return registrationEnv == EnvClient || registrationEnv == EnvShared
				default:
					return false
				}
			}()
			if !allowed {
				continue
			}

			for _, ev2 := range d.FiveMEvents {
				if ev2.Name == ev.Name && ev2.Kind == FiveMEventRegisterNet {
					found = true
					break
				}
			}
			if found {
				break
			}
		}

		if !found {
			// Emit diagnostic against the event name node if possible
			diagRange := Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 0}}
			if ev.NodeID != ast.InvalidNode {
				diagRange = getNodeRange(doc.Tree, ev.NodeID)
			}
			s.diagBuf = append(s.diagBuf, Diagnostic{
				Range:    diagRange,
				Severity: SeverityWarning,
				Code:     "fivem-unregistered-net-event",
				Message:  fmt.Sprintf("Network event '%s' triggered but no RegisterNetEvent found in the indexed workspace", ev.Name),
			})
		}
	}
}

// diagFiveMEventDirection scans for TriggerServerEvent/TriggerClientEvent calls
// that are used in the wrong direction for the current resource (server/client).
// It warns when a server script uses TriggerServerEvent or a client script uses
// TriggerClientEvent, suggesting to use TriggerEvent for local events.
func (s *Server) diagFiveMEventDirection(doc *Document) {
	if doc == nil {
		return
	}
	if !s.DiagFiveMEventDirection {
		return
	}

	// Determine the resource this document belongs to
	profile := s.getDocumentFiveMProfile(doc)
	if !profile.HasResource() {
		return
	}

	// Iterate events in this document
	for _, ev := range doc.FiveMEvents {
		// Only warn on directioned events; ignore local-only or wildcard-ish names
		if ev.Kind != FiveMEventTriggerServer && ev.Kind != FiveMEventTriggerClient {
			continue
		}
		// Determine the environment for this document
		env := profile.Env()
		// Skip shared resources
		if env == EnvShared {
			continue
		}
		// Skip empty or wildcard names
		if ev.Name == "" || ev.Name == "*" {
			continue
		}
		// Skip known built-in events to avoid noise
		if _, ok := EventsBuiltin[ev.Name]; ok {
			continue
		}

		// Compute diagnostic range
		diagRange := getNodeRange(doc.Tree, ev.NodeID)
		if ev.NodeID == ast.InvalidNode {
			// Fallback to file root if we don't have a specific node range
			diagRange = Range{Start: Position{Line: 0, Character: 0}, End: Position{Line: 0, Character: 0}}
		}

		// Emit a diagnostic depending on the direction and environment
		if ev.Kind == FiveMEventTriggerServer && env == EnvServer {
			s.diagBuf = append(s.diagBuf, Diagnostic{
				Range:    diagRange,
				Severity: SeverityWarning,
				Code:     "fivem-event-direction",
				Message:  "TriggerServerEvent in server script — use TriggerEvent for local events",
			})
		} else if ev.Kind == FiveMEventTriggerClient && env == EnvClient {
			s.diagBuf = append(s.diagBuf, Diagnostic{
				Range:    diagRange,
				Severity: SeverityWarning,
				Code:     "fivem-event-direction",
				Message:  "TriggerClientEvent in client script — use TriggerEvent for local events",
			})
		}
	}
}

// diagFiveMEventPayload validates network trigger payload counts against a
// matching RegisterNetEvent callback. Registrations without a callable handler,
// vararg handlers, or conflicting contracts are intentionally left unknown.
func (s *Server) diagFiveMEventPayload(doc *Document) {
	if doc == nil || !s.DiagFiveMEventPayload {
		return
	}
	if !s.getDocumentFiveMProfile(doc).HasResource() {
		return
	}

	for _, trigger := range doc.FiveMEvents {
		if trigger.Kind != FiveMEventTriggerServer && trigger.Kind != FiveMEventTriggerClient {
			continue
		}
		payloadCount := -int(trigger.ExtraPayloadArgs)
		// TriggerClientEvent has an event target between the name and payload.
		if trigger.Kind == FiveMEventTriggerClient {
			payloadCount--
		}
		// Find the call node containing the event-name argument and count its arguments.
		var call ast.Node
		foundCall := false
		for i := 1; i < len(doc.Tree.Nodes); i++ {
			candidate := doc.Tree.Nodes[i]
			if candidate.Kind != ast.KindCallExpr || candidate.Extra >= uint32(len(doc.Tree.ExtraList)) {
				continue
			}
			for j := uint32(0); j < candidate.Count && candidate.Extra+j < uint32(len(doc.Tree.ExtraList)); j++ {
				if doc.Tree.ExtraList[candidate.Extra+j] == trigger.NodeID {
					call = candidate
					foundCall = true
					break
				}
			}
			if foundCall {
				break
			}
		}
		if !foundCall {
			continue
		}
		payloadCount += int(call.Count) - 1
		if payloadCount < 0 {
			continue
		}

		contract, ok := s.fiveMEventPayloadContract(trigger)
		if !ok || payloadCount == contract {
			continue
		}
		s.diagBuf = append(s.diagBuf, Diagnostic{
			Range:    getNodeRange(doc.Tree, trigger.NodeID),
			Severity: SeverityWarning,
			Code:     "fivem-event-payload",
			Message:  fmt.Sprintf("Event '%s' expected %d payload arguments, got %d", trigger.Name, contract, payloadCount),
		})
	}
}

func (s *Server) fiveMEventPayloadContract(trigger FiveMEventInfo) (int, bool) {
	contracts := make(map[int]struct{})
	for _, d := range s.Documents {
		if d == nil {
			continue
		}
		env := s.getDocumentFiveMProfile(d).Env()
		if trigger.Kind == FiveMEventTriggerServer && env != EnvServer && env != EnvShared ||
			trigger.Kind == FiveMEventTriggerClient && env != EnvClient && env != EnvShared {
			continue
		}
		for _, registration := range d.FiveMEvents {
			if registration.Kind != FiveMEventRegisterNet || registration.Name != trigger.Name || registration.HandlerID == ast.InvalidNode {
				continue
			}
			if int(registration.HandlerID) >= len(d.Tree.Nodes) {
				continue
			}
			handler := d.Tree.Nodes[registration.HandlerID]
			if handler.Kind != ast.KindFunctionExpr || functionHasVararg(d, registration.HandlerID) {
				continue
			}
			count := int(handler.Count)
			if count == 0 {
				if doc := d.GetLuaDoc(registration.HandlerID); doc != nil && len(doc.Params) > 0 {
					count = len(doc.Params)
				}
			}
			contracts[count] = struct{}{}
		}
	}
	if len(contracts) != 1 {
		return 0, false
	}
	for count := range contracts {
		return count, true
	}
	return 0, false
}

func functionHasVararg(doc *Document, id ast.NodeID) bool {
	node := doc.Tree.Nodes[id]
	for i := uint32(0); i < node.Count && node.Extra+i < uint32(len(doc.Tree.ExtraList)); i++ {
		if doc.Tree.Nodes[doc.Tree.ExtraList[node.Extra+i]].Kind == ast.KindVararg {
			return true
		}
	}
	return false
}

// diagFiveMUnknownEvent scans for AddEventHandler registrations that reference
// events which have no built-in definition and no existing TriggerEvent/Trigger* in
// the workspace. It emits an INFORMATION-level diagnostic for such events.
func (s *Server) diagFiveMUnknownEvent(doc *Document) {
	if doc == nil {
		return
	}
	if !s.DiagFiveMUnknownEvent {
		return
	}

	for _, ev := range doc.FiveMEvents {
		if ev.Kind != FiveMEventAddHandler {
			continue
		}
		name := ev.Name
		if name == "" || name == "*" {
			continue
		}
		// If it's a built-in event, don't warn
		if _, ok := EventsBuiltin[name]; ok {
			continue
		}

		// Check if any document defines a Trigger for this event
		foundTrigger := false
		for _, other := range s.Documents {
			if other == nil {
				continue
			}
			for _, oe := range other.FiveMEvents {
				if oe.Kind == FiveMEventTriggerLocal || oe.Kind == FiveMEventTriggerServer || oe.Kind == FiveMEventTriggerClient {
					if oe.Name == name {
						foundTrigger = true
						break
					}
				}
			}
			if foundTrigger {
				break
			}
		}

		if !foundTrigger {
			s.diagBuf = append(s.diagBuf, Diagnostic{
				Range:    getNodeRange(doc.Tree, ev.NodeID),
				Severity: SeverityHint,
				Code:     "fivem-unknown-event",
				Message:  fmt.Sprintf("Unknown event '%s' — no trigger or built-in definition found", name),
			})
		}
	}
}
