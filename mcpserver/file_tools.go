package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type createFileArgs struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

type renameFileArgs struct {
	Path       string `json:"path"`
	NewPath    string `json:"newPath"`
	SourceHash string `json:"sourceHash"`
}

type deleteFileArgs struct {
	Path       string `json:"path"`
	SourceHash string `json:"sourceHash"`
}

// registerFileTools exposes guarded on-disk workspace file operations.
func (s *server) registerFileTools(m *mcp.Server) {
	s.tool(m, &mcp.Tool{Name: "lugo_create_file", Description: "Create a new workspace file without overwriting an existing path.", InputSchema: schema(`{"type":"object","required":["path","text"],"properties":{"path":{"type":"string"},"text":{"type":"string"}}}`)}, s.createFile)
	s.tool(m, &mcp.Tool{Name: "lugo_rename_file", Description: "Rename a workspace file when its current sourceHash matches. Returns any LSP willRename reference edits as a preview; those edits must be applied separately by the caller.", InputSchema: schema(`{"type":"object","required":["path","newPath","sourceHash"],"properties":{"path":{"type":"string"},"newPath":{"type":"string"},"sourceHash":{"type":"string"}}}`)}, s.renameFile)
	s.tool(m, &mcp.Tool{Name: "lugo_delete_file", Description: "Delete a workspace file when its current sourceHash matches.", InputSchema: schema(`{"type":"object","required":["path","sourceHash"],"properties":{"path":{"type":"string"},"sourceHash":{"type":"string"}}}`)}, s.deleteFile)
}

// fileMutationPath resolves a path against the primary root or an explicit
// @selector root while rejecting traversal and every symlink component.
func (s *server) fileMutationPath(name string, roots []string, allowMissingLeaf bool) (string, error) {
	root, rel := s.root, name
	if strings.HasPrefix(name, "@") {
		parts := strings.SplitN(filepath.ToSlash(strings.TrimPrefix(name, "@")), "/", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", fmt.Errorf("declared-root path must use @folder/path")
		}
		var found bool
		root, found = s.declaredRootForSelectorFromRoots(parts[0], roots)
		if !found {
			return "", fmt.Errorf("path does not name a declared workspace folder")
		}
		rel = filepath.FromSlash(parts[1])
	}
	if filepath.IsAbs(rel) || strings.TrimSpace(rel) == "" {
		return "", fmt.Errorf("path must be a non-empty workspace-relative path")
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workspace root")
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("cannot resolve workspace root: %w", err)
	}
	resolvedRoot, err = filepath.Abs(resolvedRoot)
	if err != nil {
		return "", err
	}
	target := filepath.Join(resolvedRoot, clean)
	current := resolvedRoot
	parts := strings.Split(clean, string(filepath.Separator))
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, statErr := os.Lstat(current)
		if os.IsNotExist(statErr) && allowMissingLeaf && i == len(parts)-1 {
			return current, nil
		}
		if statErr != nil {
			return "", statErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("mutation path must not contain symbolic links")
		}
	}
	relative, err := filepath.Rel(resolvedRoot, target)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workspace root")
	}
	return target, nil
}

func (s *server) rejectOverlay(path string) error {
	key := filepath.ToSlash(filepath.Clean(path))
	if _, ok := s.overlayState().versions[key]; ok {
		return fmt.Errorf("file has an unsaved document overlay; close it before changing the file")
	}
	return nil
}

func (s *server) createFile(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a createFileArgs
	if err := json.Unmarshal(req.Params.Arguments, &a); err != nil {
		return nil, err
	}
	if s.workspace.MaxFileSize > 0 && int64(len(a.Text)) > s.workspace.MaxFileSize {
		return nil, fmt.Errorf("file exceeds maximum file size")
	}
	s.workspaceMu.Lock()
	defer s.workspaceMu.Unlock()
	path, err := s.fileMutationPath(a.Path, s.declaredRootsLocked(), true)
	if err != nil {
		return nil, err
	}
	if err := s.rejectOverlay(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, fmt.Errorf("create file: %w", err)
	}
	if _, err = f.Write([]byte(a.Text)); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("write file: %w", err)
	}
	if err = f.Close(); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("close file: %w", err)
	}
	if err = s.notifyFileChange(ctx, path, 1); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	return textResult("file created"), nil
}

func (s *server) renameFile(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a renameFileArgs
	if err := json.Unmarshal(req.Params.Arguments, &a); err != nil {
		return nil, err
	}
	if a.SourceHash == "" {
		return nil, fmt.Errorf("sourceHash is required")
	}
	s.workspaceMu.Lock()
	defer s.workspaceMu.Unlock()
	roots := s.declaredRootsLocked()
	oldPath, err := s.fileMutationPath(a.Path, roots, false)
	if err != nil {
		return nil, err
	}
	newPath, err := s.fileMutationPath(a.NewPath, roots, true)
	if err != nil {
		return nil, err
	}
	if err := s.rejectOverlay(oldPath); err != nil {
		return nil, err
	}
	if err := s.rejectOverlay(newPath); err != nil {
		return nil, err
	}
	info, err := os.Lstat(oldPath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("source must be a regular non-symlink file")
	}
	data, err := os.ReadFile(oldPath)
	if err != nil {
		return nil, err
	}
	if got := sourceHash(data); got != a.SourceHash {
		return nil, fmt.Errorf("sourceHash mismatch: current file hash is %s", got)
	}
	if _, err := os.Lstat(newPath); err == nil {
		return nil, fmt.Errorf("destination already exists")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	var willRename json.RawMessage
	params, _ := json.Marshal(map[string]any{"files": []any{map[string]string{"oldUri": s.workspace.MCPDocumentURI(oldPath), "newUri": s.workspace.MCPDocumentURI(newPath)}}})
	if raw, requestErr := s.request(ctx, "workspace/willRenameFiles", params); requestErr == nil && len(raw) > 0 && string(raw) != "null" {
		willRename = raw
	}
	// Link then unlink gives no-overwrite semantics on supported workspace filesystems.
	if err := os.Link(oldPath, newPath); err != nil {
		return nil, fmt.Errorf("rename destination unavailable: %w", err)
	}
	if err := os.Remove(oldPath); err != nil {
		_ = os.Remove(newPath)
		return nil, fmt.Errorf("rename source could not be removed: %w", err)
	}
	if err := s.notifyFileChange(ctx, oldPath, 3); err != nil {
		_ = os.Link(newPath, oldPath)
		_ = os.Remove(newPath)
		return nil, err
	}
	if err := s.notifyFileChange(ctx, newPath, 1); err != nil {
		_ = os.Link(newPath, oldPath)
		_ = os.Remove(newPath)
		return nil, err
	}
	result := map[string]any{"message": "file renamed", "referenceEditsApplied": false}
	if len(willRename) > 0 {
		result["willRenameEdit"] = json.RawMessage(willRename)
	}
	encoded, _ := json.Marshal(result)
	return textResult(string(encoded)), nil
}

func (s *server) deleteFile(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var a deleteFileArgs
	if err := json.Unmarshal(req.Params.Arguments, &a); err != nil {
		return nil, err
	}
	if a.SourceHash == "" {
		return nil, fmt.Errorf("sourceHash is required")
	}
	s.workspaceMu.Lock()
	defer s.workspaceMu.Unlock()
	path, err := s.fileMutationPath(a.Path, s.declaredRootsLocked(), false)
	if err != nil {
		return nil, err
	}
	if err := s.rejectOverlay(path); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("file must be a regular non-symlink file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if got := sourceHash(data); got != a.SourceHash {
		return nil, fmt.Errorf("sourceHash mismatch: current file hash is %s", got)
	}
	backup, err := os.CreateTemp(filepath.Dir(path), ".lugo-delete-*")
	if err != nil {
		return nil, err
	}
	backupPath := backup.Name()
	_ = backup.Close()
	_ = os.Remove(backupPath)
	if err := os.Link(path, backupPath); err != nil {
		return nil, fmt.Errorf("prepare delete: %w", err)
	}
	if err := os.Remove(path); err != nil {
		_ = os.Remove(backupPath)
		return nil, err
	}
	if err := s.notifyFileChange(ctx, path, 3); err != nil {
		_ = os.Link(backupPath, path)
		_ = os.Remove(backupPath)
		return nil, err
	}
	_ = os.Remove(backupPath)
	return textResult("file deleted"), nil
}

func (s *server) notifyFileChange(ctx context.Context, path string, kind int) error {
	params, _ := json.Marshal(map[string]any{"changes": []any{map[string]any{"uri": s.workspace.MCPDocumentURI(path), "type": kind}}})
	if err := s.workspace.MCPNotifyContext(ctx, "workspace/didChangeWatchedFiles", params); err != nil {
		return fmt.Errorf("notify workspace file change: %w", err)
	}
	if _, err := s.request(ctx, "lugo/reindex", json.RawMessage(`{}`)); err != nil {
		return fmt.Errorf("reindex workspace: %w", err)
	}
	return nil
}
