package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type vscodeApplyEndpoint struct {
	Root  string `json:"root"`
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

type vscodeApplyRequest struct {
	OperationID string `json:"operationId"`
	Path        string `json:"path"`
	Version     int    `json:"version"`
	SourceHash  string `json:"sourceHash"`
	Text        string `json:"text"`
}

type vscodeApplyFile struct {
	Path       string `json:"path"`
	Version    int    `json:"version"`
	SourceHash string `json:"sourceHash"`
	Text       string `json:"text"`
}

type vscodeApplyBatchRequest struct {
	OperationID string            `json:"operationId"`
	Files       []vscodeApplyFile `json:"files"`
}

type vscodeApplyFileResult struct {
	Path       string `json:"path"`
	Version    int    `json:"version"`
	SourceHash string `json:"sourceHash"`
	Text       string `json:"text,omitempty"`
}

type vscodeApplyResponse struct {
	OperationID string                  `json:"operationId,omitempty"`
	State       string                  `json:"state,omitempty"`
	Applied     bool                    `json:"applied"`
	Version     int                     `json:"version"`
	SourceHash  string                  `json:"sourceHash"`
	Error       string                  `json:"error"`
	Path        string                  `json:"path,omitempty"`
	Text        string                  `json:"text,omitempty"`
	Files       []vscodeApplyFileResult `json:"files,omitempty"`
	Operations  []vscodeApplyRootResult `json:"operations,omitempty"`
}

type vscodeApplyRootResult struct {
	Root        string                  `json:"root"`
	OperationID string                  `json:"operationId"`
	State       string                  `json:"state"`
	Applied     bool                    `json:"applied"`
	Files       []vscodeApplyFileResult `json:"files,omitempty"`
	Error       string                  `json:"error,omitempty"`
}

func (s *server) applyToVSCode(ctx context.Context, path, expectedHash string, version int, text string) (vscodeApplyResponse, error) {
	return s.applyToVSCodeBatch(ctx, []vscodeApplyFile{{Path: path, SourceHash: expectedHash, Version: version, Text: text}})
}

func (s *server) applyToVSCodeBatch(ctx context.Context, files []vscodeApplyFile) (vscodeApplyResponse, error) {
	return s.applyToVSCodeBatchWithRoots(ctx, files, s.declaredRoots())
}

// applyToVSCodeBatchWithRoots uses the caller's workspace-root snapshot. The
// caller may hold workspaceMu while it keeps authorization and writes atomic.
func (s *server) applyToVSCodeBatchWithRoots(ctx context.Context, files []vscodeApplyFile, roots []string) (vscodeApplyResponse, error) {
	if len(files) == 0 {
		return vscodeApplyResponse{}, fmt.Errorf("VS Code apply batch is empty")
	}
	type rootBatch struct {
		root     string
		files    []vscodeApplyFile
		endpoint vscodeApplyEndpoint
		address  string
	}
	byRoot := make(map[string]*rootBatch)
	order := make([]string, 0)
	seen := make(map[string]bool, len(files))
	// Resolve every file and every bridge before the first write. Preserve the
	// declared root as part of the destination identity, even for equal basenames.
	for _, file := range files {
		var path, root string
		var err error
		if isUntitledDocumentURI(file.Path) {
			_, path, _, err = s.documentReference(file.Path)
			if err == nil {
				root = declaredRootContaining(path, roots)
			}
		} else {
			path, err = s.applyEditPathWithRoots(file.Path, roots)
			if err == nil {
				root = declaredRootContaining(path, roots)
			}
		}
		if err != nil {
			return vscodeApplyResponse{}, fmt.Errorf("%s: %w", file.Path, err)
		}
		if root == "" {
			return vscodeApplyResponse{}, fmt.Errorf("%s: path does not name a declared workspace folder", file.Path)
		}
		relative := file.Path
		if !isUntitledDocumentURI(file.Path) {
			relative, err = filepath.Rel(root, path)
			if err != nil || filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				return vscodeApplyResponse{}, fmt.Errorf("%s: invalid workspace-relative path", file.Path)
			}
			file.Path = filepath.ToSlash(relative)
		}
		key := filepath.Clean(path)
		if seen[key] {
			return vscodeApplyResponse{}, fmt.Errorf("workspace edit contains colliding paths")
		}
		seen[key] = true
		batch := byRoot[root]
		if batch == nil {
			batch = &rootBatch{root: root}
			byRoot[root] = batch
			order = append(order, root)
		}
		batch.files = append(batch.files, file)
	}
	for _, root := range order {
		batch := byRoot[root]
		endpoint, address, err := s.readVSCodeApplyEndpointForRoot(root)
		if err != nil {
			return vscodeApplyResponse{}, fmt.Errorf("workspace root %s: %w", root, err)
		}
		batch.endpoint, batch.address = endpoint, address
	}
	combined := vscodeApplyResponse{Applied: true, State: "applied"}
	var onlyResult vscodeApplyResponse
	for _, root := range order {
		batch := byRoot[root]
		result, err := s.applyToVSCodeEndpoint(ctx, batch.files, batch.endpoint, batch.address)
		onlyResult = result
		fileResults := result.Files
		if len(batch.files) == 1 && len(fileResults) == 0 && result.Applied {
			fileResults = []vscodeApplyFileResult{{Path: batch.files[0].Path, Version: result.Version, SourceHash: result.SourceHash}}
		}
		entry := vscodeApplyRootResult{Root: root, OperationID: result.OperationID, State: result.State, Applied: result.Applied, Files: fileResults}
		if err != nil {
			if len(order) == 1 {
				return result, err
			}
			entry.Error = err.Error()
			combined.Operations = append(combined.Operations, entry)
			combined.Applied = false
			combined.State = "partial"
			if result.State == "indeterminate" {
				combined.State = "indeterminate"
			}
			for _, fileResult := range fileResults {
				fileResult.Path = "@" + s.declaredRootSelectorFromRoots(root, roots) + "/" + fileResult.Path
				combined.Files = append(combined.Files, fileResult)
			}
			return combined, fmt.Errorf("VS Code apply stopped after root %s (%s); successful roots must be reconciled and this operation is not atomic across endpoints: %w", root, result.OperationID, err)
		}
		entry.Applied = true
		combined.Operations = append(combined.Operations, entry)
		for _, fileResult := range fileResults {
			fileResult.Path = "@" + s.declaredRootSelectorFromRoots(root, roots) + "/" + fileResult.Path
			combined.Files = append(combined.Files, fileResult)
		}
		if combined.OperationID == "" {
			combined.OperationID = result.OperationID
		}
	}
	if len(order) == 1 {
		return onlyResult, nil
	}
	return combined, nil
}

func (s *server) applyToVSCodeEndpoint(ctx context.Context, files []vscodeApplyFile, endpoint vscodeApplyEndpoint, address string) (vscodeApplyResponse, error) {
	var operationIDBytes [16]byte
	if _, err := rand.Read(operationIDBytes[:]); err != nil {
		return vscodeApplyResponse{}, fmt.Errorf("create apply operation id: %w", err)
	}
	operationID := fmt.Sprintf("%x", operationIDBytes)
	transport := vscodeApplyTransport(address)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	for i := range files {
		files[i].Path = filepath.ToSlash(files[i].Path)
		if strings.HasPrefix(files[i].Path, "@") {
			_, rel, ok := strings.Cut(strings.TrimPrefix(files[i].Path, "@"), "/")
			if ok {
				files[i].Path = rel
			}
		}
	}
	var payload any = vscodeApplyBatchRequest{OperationID: operationID, Files: files}
	if len(files) == 1 {
		payload = vscodeApplyRequest{OperationID: operationID, Path: files[0].Path, Version: files[0].Version, SourceHash: files[0].SourceHash, Text: files[0].Text}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return vscodeApplyResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1/apply", bytes.NewReader(body))
	if err != nil {
		return vscodeApplyResponse{}, err
	}
	req.Header.Set("Authorization", "Bearer "+endpoint.Token)
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return indeterminateVSCodeApply(operationID, err)
	}
	defer response.Body.Close()
	responseData, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil {
		return indeterminateVSCodeApply(operationID, fmt.Errorf("read response: %w", err))
	}
	if len(responseData) > 4096 {
		return indeterminateVSCodeApply(operationID, fmt.Errorf("response exceeded size limit"))
	}
	var result vscodeApplyResponse
	if err := json.Unmarshal(responseData, &result); err != nil {
		return indeterminateVSCodeApply(operationID, fmt.Errorf("invalid response: %w", err))
	}
	if response.StatusCode != http.StatusOK || !result.Applied {
		message := strings.TrimSpace(result.Error)
		if message == "" {
			message = response.Status
		}
		return result, fmt.Errorf("VS Code rejected workspace edit: %s", message)
	}
	if result.OperationID != operationID || result.State != "applied" {
		return indeterminateVSCodeApply(operationID, fmt.Errorf("VS Code returned an unconfirmed state"))
	}
	if len(files) == 1 && len(result.Files) == 0 {
		if result.Version <= files[0].Version || result.SourceHash != sourceHash([]byte(files[0].Text)) {
			return result, fmt.Errorf("VS Code apply acknowledgement does not match the requested result")
		}
		return result, nil
	}
	if len(result.Files) != len(files) {
		return indeterminateVSCodeApply(operationID, fmt.Errorf("VS Code apply acknowledgement has an incomplete file set"))
	}
	seen := make(map[string]bool, len(files))
	for i, file := range files {
		ack := result.Files[i]
		if ack.Path != file.Path || seen[ack.Path] || ack.Version <= file.Version || ack.SourceHash != sourceHash([]byte(file.Text)) {
			return indeterminateVSCodeApply(operationID, fmt.Errorf("VS Code apply acknowledgement does not match file %q", file.Path))
		}
		seen[ack.Path] = true
	}
	return result, nil
}

func indeterminateVSCodeApply(operationID string, cause error) (vscodeApplyResponse, error) {
	return vscodeApplyResponse{OperationID: operationID, State: "indeterminate"}, fmt.Errorf("VS Code apply operation %s has indeterminate outcome; reconcile before retrying: %w", operationID, cause)
}

func (s *server) readVSCodeApplyEndpoint() (vscodeApplyEndpoint, string, error) {
	return s.readVSCodeApplyEndpointForRoot(s.root)
}

func (s *server) readVSCodeApplyEndpointForRoot(root string) (vscodeApplyEndpoint, string, error) {
	endpointPath := ""
	if raw := os.Getenv("LUGO_MCP_APPLY_ENDPOINTS"); raw != "" {
		var endpoints map[string]string
		if err := json.Unmarshal([]byte(raw), &endpoints); err != nil {
			return vscodeApplyEndpoint{}, "", fmt.Errorf("invalid VS Code apply endpoint mapping: %w", err)
		}
		canonical, err := canonicalSnapshotRoot(root)
		if err != nil {
			return vscodeApplyEndpoint{}, "", err
		}
		for declared, path := range endpoints {
			resolved, err := canonicalSnapshotRoot(declared)
			if err == nil && resolved == canonical {
				endpointPath = path
				break
			}
		}
	}
	if endpointPath == "" && filepath.Clean(root) == filepath.Clean(s.root) {
		endpointPath = os.Getenv("LUGO_MCP_APPLY_ENDPOINT")
	}
	if endpointPath == "" {
		return vscodeApplyEndpoint{}, "", fmt.Errorf("VS Code apply bridge is unavailable")
	}
	dirInfo, err := os.Lstat(filepath.Dir(endpointPath))
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 || dirInfo.Mode().Perm()&0077 != 0 {
		return vscodeApplyEndpoint{}, "", fmt.Errorf("VS Code apply endpoint directory is not private")
	}
	info, err := os.Lstat(endpointPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return vscodeApplyEndpoint{}, "", fmt.Errorf("VS Code apply endpoint is missing or not private")
	}
	file, err := os.Open(endpointPath)
	if err != nil {
		return vscodeApplyEndpoint{}, "", err
	}
	defer file.Close()
	openedInfo, err := file.Stat()
	if err != nil || !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) {
		return vscodeApplyEndpoint{}, "", fmt.Errorf("VS Code apply endpoint changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil {
		return vscodeApplyEndpoint{}, "", err
	}
	if len(data) > 4096 {
		return vscodeApplyEndpoint{}, "", fmt.Errorf("VS Code apply endpoint exceeded size limit")
	}
	var endpoint vscodeApplyEndpoint
	if err := json.Unmarshal(data, &endpoint); err != nil {
		return vscodeApplyEndpoint{}, "", fmt.Errorf("invalid VS Code apply endpoint: %w", err)
	}
	root, err = canonicalSnapshotRoot(root)
	if err != nil || endpoint.Root != root || endpoint.Host != "127.0.0.1" || endpoint.Port < 1 || endpoint.Port > 65535 || len(endpoint.Token) < 32 {
		return vscodeApplyEndpoint{}, "", fmt.Errorf("VS Code apply endpoint does not match this workspace")
	}
	address := net.JoinHostPort(endpoint.Host, fmt.Sprint(endpoint.Port))
	return endpoint, address, nil
}

func vscodeApplyTransport(address string) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", address)
	}}
}
