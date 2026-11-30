package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const vscodeApplyStatusLimit = 64 << 20

var vscodeOperationIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

// registerStatusTools exposes read-only reconciliation for an interrupted
// editor apply. Wire it from server.registerTools when assembling the catalog.
func (s *server) registerStatusTools(m *mcp.Server) {
	s.tool(m, &mcp.Tool{
		Name:         "lugo_vscode_apply_status",
		Description:  "Check and reconcile a VS Code workspace edit by operationId. Unknown or expired IDs must not be retried as applies.",
		InputSchema:  schema(`{"type":"object","required":["operationId"],"properties":{"operationId":{"type":"string","pattern":"^[a-f0-9]{32}$"},"root":{"type":"string"}}}`),
		OutputSchema: schema(`{"type":"object","required":["operationId","state"],"properties":{"operationId":{"type":"string"},"state":{"type":"string"},"applied":{"type":"boolean"},"reconciled":{"type":"boolean"},"version":{"type":"integer"},"sourceHash":{"type":"string"},"error":{"type":"string"}}}`),
	}, s.vscodeApplyOperationStatus)
}

func (s *server) vscodeApplyOperationStatus(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if req == nil || req.Params == nil {
		return nil, fmt.Errorf("operationId is required")
	}
	var args struct {
		OperationID string `json:"operationId"`
		Root        string `json:"root"`
	}
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil || !vscodeOperationIDPattern.MatchString(args.OperationID) {
		return nil, fmt.Errorf("operationId must be 32 lowercase hexadecimal characters")
	}
	root := s.root
	roots := s.declaredRoots()
	primaryRoot, _ := canonicalSnapshotRoot(s.root)
	if args.Root != "" {
		var found bool
		root, found = s.declaredRootForSelectorFromRoots(strings.TrimPrefix(args.Root, "@"), roots)
		if !found {
			return nil, fmt.Errorf("root does not name a declared workspace folder")
		}
	}
	selectedRoot, _ := canonicalSnapshotRoot(root)
	isPrimary := primaryRoot != "" && primaryRoot == selectedRoot
	endpoint, address, err := s.readVSCodeApplyEndpointForRoot(root)
	if err != nil {
		return nil, err
	}
	transport := vscodeApplyTransport(address)
	defer transport.CloseIdleConnections()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1/status/"+args.OperationID, nil)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+endpoint.Token)
	response, err := (&http.Client{Transport: transport}).Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("read VS Code apply status: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, vscodeApplyStatusLimit+1))
	if err != nil {
		return nil, fmt.Errorf("read VS Code apply status: %w", err)
	}
	if len(data) > vscodeApplyStatusLimit {
		return nil, fmt.Errorf("VS Code apply status exceeded size limit")
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("VS Code apply status request failed: %s", response.Status)
	}
	var result vscodeApplyResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("invalid VS Code apply status response")
	}
	if result.OperationID != "" && result.OperationID != args.OperationID {
		return nil, fmt.Errorf("VS Code apply status returned a different operationId")
	}
	switch result.State {
	case "unknown", "expired":
		result.OperationID = args.OperationID
		result.Applied = false
		return structuredJSONResult(result), nil
	case "pending":
		result.OperationID = args.OperationID
		result.Applied = false
		return structuredJSONResult(result), nil
	case "rejected":
		result.OperationID = args.OperationID
		result.Applied = false
		return structuredJSONResult(result), nil
	case "applied":
		if !result.Applied {
			return nil, fmt.Errorf("VS Code apply status has invalid applied result")
		}
		if len(result.Files) > 0 {
			if len(result.Files) < 2 {
				return nil, fmt.Errorf("VS Code apply status has invalid batch result")
			}
			seen := make(map[string]bool, len(result.Files))
			for _, file := range result.Files {
				if !isPrimary {
					file.Path = "@" + s.declaredRootSelectorFromRoots(root, roots) + "/" + file.Path
				}
				if file.Path == "" || file.Text == "" && file.SourceHash != sourceHash(nil) || sourceHash([]byte(file.Text)) != file.SourceHash || file.Version < 1 || seen[file.Path] {
					return nil, fmt.Errorf("VS Code apply status has invalid batch result")
				}
				seen[file.Path] = true
			}
			reconciled := make([]map[string]any, 0, len(result.Files))
			for _, file := range result.Files {
				if err := s.reconcileVSCodeApply(ctx, vscodeApplyResponse{OperationID: args.OperationID, State: "applied", Applied: true, Path: file.Path, Text: file.Text, Version: file.Version, SourceHash: file.SourceHash}); err != nil {
					return nil, err
				}
				reconciled = append(reconciled, map[string]any{"path": file.Path, "version": file.Version, "sourceHash": file.SourceHash})
			}
			return structuredJSONResult(map[string]any{"operationId": args.OperationID, "state": "applied", "applied": true, "reconciled": true, "files": reconciled}), nil
		}
		// Older bridges only report the acknowledgement. Preserve that status,
		// while requiring the operation payload before claiming reconciliation.
		if result.Path == "" && result.Text == "" {
			result.OperationID = args.OperationID
			return structuredJSONResult(map[string]any{"operationId": args.OperationID, "state": "applied", "applied": true, "reconciled": false, "version": result.Version, "sourceHash": result.SourceHash}), nil
		}
		if result.Path == "" || !strings.EqualFold(result.SourceHash, sourceHash([]byte(result.Text))) || result.Version < 1 {
			return nil, fmt.Errorf("VS Code apply status has invalid applied result")
		}
		if !isPrimary {
			result.Path = "@" + s.declaredRootSelectorFromRoots(root, roots) + "/" + result.Path
		}
		if err := s.reconcileVSCodeApply(ctx, result); err != nil {
			return nil, err
		}
		result.OperationID = args.OperationID
		result.Text = ""
		return structuredJSONResult(map[string]any{"operationId": args.OperationID, "state": "applied", "applied": true, "reconciled": true, "version": result.Version, "sourceHash": result.SourceHash}), nil
	default:
		return nil, fmt.Errorf("VS Code apply status returned an unsupported state")
	}
}

func (s *server) reconcileVSCodeApply(ctx context.Context, result vscodeApplyResponse) error {
	if !vscodeOperationIDPattern.MatchString(result.OperationID) {
		return fmt.Errorf("VS Code apply status has invalid operationId")
	}
	roots := s.declaredRoots()
	root := s.root
	inputPath := result.Path
	untitled := isUntitledDocumentURI(inputPath)
	uri := ""
	var path string
	if untitled {
		var err error
		uri, path, _, err = s.documentReference(inputPath)
		if err != nil {
			return fmt.Errorf("VS Code apply status path: %w", err)
		}
	} else if strings.HasPrefix(inputPath, "@") {
		parts := strings.SplitN(strings.TrimPrefix(inputPath, "@"), "/", 2)
		if len(parts) != 2 {
			return fmt.Errorf("VS Code apply status has an invalid workspace path")
		}
		var found bool
		root, found = s.declaredRootForSelectorFromRoots(parts[0], roots)
		if !found {
			return fmt.Errorf("VS Code apply status has an invalid workspace path")
		}
		inputPath = parts[1]
	}
	primaryRoot, _ := canonicalSnapshotRoot(s.root)
	selectedRoot, _ := canonicalSnapshotRoot(root)
	isPrimary := primaryRoot != "" && primaryRoot == selectedRoot
	if !untitled {
		if strings.Contains(inputPath, `\`) || filepath.IsAbs(inputPath) || filepath.ToSlash(filepath.Clean(filepath.FromSlash(inputPath))) != inputPath || strings.HasPrefix(inputPath, "../") || inputPath == ".." || !strings.HasSuffix(strings.ToLower(inputPath), ".lua") {
			return fmt.Errorf("VS Code apply status has an invalid workspace path")
		}
		var err error
		path, err = s.applyEditPathWithRoots(result.Path, roots)
		if err != nil {
			return fmt.Errorf("VS Code apply status path: %w", err)
		}
		uri = s.workspace.MCPDocumentURI(path)
	}
	if err := s.importVSCodeSnapshot(ctx); err != nil {
		return fmt.Errorf("refresh VS Code snapshot before reconciliation: %w", err)
	}
	state := s.snapshotState()
	state.mu.Lock()
	defer state.mu.Unlock()
	rootState := stateForSnapshotRoot(state, root, isPrimary)
	name := untitledSnapshotPrefix + uri
	if !untitled {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(relative)
	}
	s.workspaceMu.Lock()
	defer s.workspaceMu.Unlock()
	previous, imported := rootState.files[name]
	if imported && (result.Version < previous.version || (result.Version == previous.version && previous.text != result.Text)) {
		return fmt.Errorf("VS Code apply result is older than the imported snapshot")
	}
	if !imported || previous.version != result.Version || previous.text != result.Text {
		method := "textDocument/didOpen"
		params := map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "lua", "version": result.Version, "text": result.Text}}
		if imported {
			method = "textDocument/didChange"
			params = map[string]any{"textDocument": map[string]any{"uri": uri, "version": result.Version}, "contentChanges": []any{map[string]string{"text": result.Text}}}
		}
		data, _ := json.Marshal(params)
		if err := s.workspace.MCPNotifyContext(ctx, method, data); err != nil {
			return fmt.Errorf("update reconciled VS Code buffer: %w", err)
		}
	}
	rootState.files[name] = importedSnapshotDoc{version: result.Version, text: result.Text}
	if _, err := s.request(ctx, "lugo/reindex", json.RawMessage(`{}`)); err != nil {
		return fmt.Errorf("reindex reconciled VS Code buffer: %w", err)
	}
	return nil
}

func structuredJSONResult(value any) *mcp.CallToolResult {
	data, _ := json.Marshal(value)
	return structuredResult(string(data))
}
