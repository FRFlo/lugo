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

type workspacePendingEdit struct {
	path, relative, uri   string
	original, replacement []byte
	mode                  os.FileMode
	version               int
	overlay               bool
	vscode                bool
}

// registerApplyEditTools registers the explicit, hash-guarded disk edit tool.
// It is kept separate so integrations can opt into the destructive operation.
func (s *server) registerApplyEditTools(m *mcp.Server) {
	s.tool(m, &mcp.Tool{
		Name:         "lugo_apply_workspace_edit",
		Description:  "Apply validated workspace edits to saved files or open buffers. Requires each sourceHash and, for open buffers, the current version. Untitled buffers are routed to the first workspace folder in multi-root workspaces.",
		InputSchema:  schema(`{"type":"object","required":["edits"],"properties":{"edits":{"type":"array","minItems":1,"items":{"type":"object","required":["path","sourceHash","edits"],"properties":{"path":{"type":"string"},"sourceHash":{"type":"string","minLength":1},"version":{"type":"integer","minimum":0},"edits":{"type":"array","items":{"type":"object","required":["range","newText"],"properties":{"range":{"type":"object","required":["start","end"],"properties":{"start":{"type":"object","required":["line","character"],"properties":{"line":{"type":"integer","minimum":0},"character":{"type":"integer","minimum":0}}},"end":{"type":"object","required":["line","character"],"properties":{"line":{"type":"integer","minimum":0},"character":{"type":"integer","minimum":0}}}}},"newText":{"type":"string"}}}}}}}}}`),
		OutputSchema: schema(`{"type":"object","required":["applied","files"]}`),
	}, s.applyWorkspaceEdit)
}

func (s *server) applyWorkspaceEdit(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if req == nil || req.Params == nil {
		return nil, fmt.Errorf("edits are required")
	}
	var args struct {
		Edits []workspaceFileEdits `json:"edits"`
	}
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, fmt.Errorf("invalid workspace edit: %w", err)
	}
	if len(args.Edits) == 0 {
		return nil, fmt.Errorf("at least one edit is required")
	}
	for _, file := range args.Edits {
		if strings.TrimSpace(file.SourceHash) == "" {
			return nil, fmt.Errorf("%s: sourceHash is required", file.Path)
		}
	}

	// Validate all paths, hashes, UTF-16 ranges and overlaps before writing any
	// file. validateEdits only creates in-memory previews.
	validation, err := s.validateDeclaredWorkspaceEdits(ctx, req)
	if err != nil {
		return nil, err
	}
	var checked struct {
		Valid bool `json:"valid"`
		Files []struct {
			Path    string `json:"path"`
			Valid   bool   `json:"valid"`
			Preview string `json:"preview"`
		} `json:"files"`
		Errors []string `json:"errors"`
	}
	raw, _ := json.Marshal(validation.StructuredContent)
	if err := json.Unmarshal(raw, &checked); err != nil || !checked.Valid {
		if err != nil {
			return nil, fmt.Errorf("read workspace edit validation: %w", err)
		}
		return nil, fmt.Errorf("workspace edit rejected: %s", strings.Join(checked.Errors, "; "))
	}
	if len(checked.Files) != len(args.Edits) {
		return nil, fmt.Errorf("workspace edit validation returned an incomplete file set")
	}

	pendingFiles := make([]workspacePendingEdit, 0, len(args.Edits))
	s.workspaceMu.Lock()
	declaredRoots := s.declaredRootsLocked()
	// Revalidate while holding the write lock so root membership, document
	// versions, source hashes and previews all describe the same workspace state
	// used to resolve and commit the edits.
	validation, err = s.validateDeclaredWorkspaceEditsLocked(req, declaredRoots)
	if err != nil {
		s.workspaceMu.Unlock()
		return nil, err
	}
	raw, _ = json.Marshal(validation.StructuredContent)
	if err := json.Unmarshal(raw, &checked); err != nil || !checked.Valid {
		s.workspaceMu.Unlock()
		if err != nil {
			return nil, fmt.Errorf("read workspace edit validation: %w", err)
		}
		return nil, fmt.Errorf("workspace edit rejected: %s", strings.Join(checked.Errors, "; "))
	}
	state := s.overlayState()
	for i, file := range args.Edits {
		var path, uri string
		if isUntitledDocumentURI(file.Path) {
			uri, path, _, err = s.documentReference(file.Path)
		} else {
			path, err = s.applyEditPathWithRootsAllowMissingLeaf(file.Path, declaredRoots)
			if err == nil {
				uri = s.workspace.MCPDocumentURI(path)
			}
		}
		if err != nil {
			s.workspaceMu.Unlock()
			return nil, fmt.Errorf("%s: %w", file.Path, err)
		}
		key := filepath.ToSlash(filepath.Clean(path))
		if version, open := state.versions[key]; open {
			if file.Version == nil || *file.Version != version {
				s.workspaceMu.Unlock()
				return nil, fmt.Errorf("%s: open buffer version mismatch", file.Path)
			}
			doc := s.workspace.Documents[uri]
			if doc == nil || doc.Tree == nil {
				s.workspaceMu.Unlock()
				return nil, fmt.Errorf("%s: open buffer is not indexed", file.Path)
			}
			original := doc.Source()
			if sourceHash(original) != file.SourceHash {
				s.workspaceMu.Unlock()
				return nil, fmt.Errorf("%s: buffer changed after validation", file.Path)
			}
			pendingFiles = append(pendingFiles, workspacePendingEdit{path: path, relative: file.Path, uri: uri, original: original, replacement: []byte(checked.Files[i].Preview), version: version, overlay: true})
			continue
		}
		if isUntitledDocumentURI(file.Path) {
			if snapshotDoc, imported := importedUntitledDocument(s, uri); imported {
				if file.Version == nil || *file.Version != snapshotDoc.version {
					s.workspaceMu.Unlock()
					return nil, fmt.Errorf("%s: VS Code buffer version mismatch", file.Path)
				}
				indexed := s.workspace.Documents[uri]
				if indexed == nil || indexed.Tree == nil || sourceHash(indexed.Source()) != file.SourceHash {
					s.workspaceMu.Unlock()
					return nil, fmt.Errorf("%s: VS Code buffer changed after validation", file.Path)
				}
				pendingFiles = append(pendingFiles, workspacePendingEdit{path: path, relative: file.Path, uri: uri, original: []byte(snapshotDoc.text), replacement: []byte(checked.Files[i].Preview), version: snapshotDoc.version, overlay: true, vscode: true})
				continue
			}
			s.workspaceMu.Unlock()
			return nil, fmt.Errorf("%s: untitled buffer is not synchronized from VS Code", file.Path)
		}
		root := declaredRootContaining(path, declaredRoots)
		relative, relErr := filepath.Rel(root, path)
		if root != "" && relErr == nil && !filepath.IsAbs(relative) {
			if rootState := s.snapshotStateForRoot(root); rootState != nil {
				if doc, open := rootState.files[filepath.ToSlash(relative)]; open {
					if file.Version == nil || *file.Version != doc.version {
						s.workspaceMu.Unlock()
						return nil, fmt.Errorf("%s: VS Code buffer version mismatch", file.Path)
					}
					indexed := s.workspace.Documents[s.workspace.MCPDocumentURI(path)]
					if indexed == nil || indexed.Tree == nil || sourceHash(indexed.Source()) != file.SourceHash {
						s.workspaceMu.Unlock()
						return nil, fmt.Errorf("%s: VS Code buffer changed after validation", file.Path)
					}
					pendingFiles = append(pendingFiles, workspacePendingEdit{path: path, relative: file.Path, uri: uri, original: []byte(doc.text), replacement: []byte(checked.Files[i].Preview), version: doc.version, overlay: true, vscode: true})
					continue
				}
			}
		}
		info, err := os.Stat(path)
		if err != nil {
			s.workspaceMu.Unlock()
			return nil, fmt.Errorf("%s: %w", file.Path, err)
		}
		if !info.Mode().IsRegular() {
			s.workspaceMu.Unlock()
			return nil, fmt.Errorf("%s: edit target must be a regular file", file.Path)
		}
		original, err := os.ReadFile(path)
		if err != nil {
			s.workspaceMu.Unlock()
			return nil, fmt.Errorf("%s: %w", file.Path, err)
		}
		if sourceHash(original) != file.SourceHash {
			s.workspaceMu.Unlock()
			return nil, fmt.Errorf("%s: source changed after validation", file.Path)
		}
		pendingFiles = append(pendingFiles, workspacePendingEdit{path: path, relative: file.Path, original: original, replacement: []byte(checked.Files[i].Preview), mode: info.Mode().Perm()})
	}
	openCount := 0
	for _, file := range pendingFiles {
		if file.overlay {
			openCount++
		}
	}
	seenPaths := make(map[string]bool, len(pendingFiles))
	for _, file := range pendingFiles {
		key := filepath.Clean(file.path)
		if seenPaths[key] {
			s.workspaceMu.Unlock()
			return nil, fmt.Errorf("workspace edit contains colliding paths; no file was changed")
		}
		seenPaths[key] = true
	}
	if openCount > 0 {
		openFiles := make([]workspacePendingEdit, 0, openCount)
		for _, file := range pendingFiles {
			if file.overlay {
				openFiles = append(openFiles, file)
			}
		}
		vscodeCount := 0
		for _, file := range openFiles {
			if file.vscode {
				vscodeCount++
			}
		}
		applied := make([]string, 0, len(pendingFiles))
		atomic := true
		for _, file := range openFiles {
			version := state.versions[filepath.ToSlash(filepath.Clean(file.path))]
			if file.vscode {
				if isUntitledDocumentURI(file.relative) {
					version = importedUntitledVersion(s, file.uri)
				} else {
					root := declaredRootContaining(file.path, declaredRoots)
					relative, _ := filepath.Rel(root, file.path)
					rootState := s.snapshotStateForRoot(root)
					version = rootState.files[filepath.ToSlash(relative)].version
				}
			}
			if version != file.version {
				s.workspaceMu.Unlock()
				return nil, fmt.Errorf("%s: open buffer version changed before apply", file.relative)
			}
		}
		var vscodeAcks map[string]vscodeApplyFileResult
		if vscodeCount > 0 {
			batch := make([]vscodeApplyFile, 0, vscodeCount)
			for _, file := range openFiles {
				if file.vscode {
					batch = append(batch, vscodeApplyFile{Path: file.relative, Version: file.version, SourceHash: sourceHash(file.original), Text: string(file.replacement)})
				}
			}
			ack, err := s.applyToVSCodeBatchWithRoots(ctx, batch, declaredRoots)
			if err != nil {
				// Earlier roots may already have committed. Bring those known results
				// into the local workspace before reporting the cross-endpoint partial.
				if len(ack.Files) > 0 {
					ackByPath := make(map[string]vscodeApplyFileResult, len(ack.Files))
					for _, result := range ack.Files {
						ackByPath[result.Path] = result
					}
					for _, file := range openFiles {
						if !file.vscode {
							continue
						}
						root := declaredRootContaining(file.path, declaredRoots)
						name := file.relative
						if !isUntitledDocumentURI(file.relative) {
							relative, relErr := filepath.Rel(root, file.path)
							if relErr != nil {
								continue
							}
							name = filepath.ToSlash(relative)
						}
						selector := s.declaredRootSelectorFromRoots(root, declaredRoots)
						result, ok := ackByPath["@"+selector+"/"+name]
						if !ok {
							result, ok = ackByPath[name]
						}
						if !ok {
							continue
						}
						params, _ := json.Marshal(map[string]any{"textDocument": map[string]any{"uri": s.workspace.MCPDocumentURI(file.path), "version": result.Version}, "contentChanges": []any{map[string]string{"text": string(file.replacement)}}})
						if notifyErr := s.workspace.MCPNotifyContext(ctx, "textDocument/didChange", params); notifyErr != nil {
							err = fmt.Errorf("partial VS Code apply acknowledged for %s but local reconciliation failed: %w; original apply error: %v", file.relative, notifyErr, err)
							break
						}
						rootState := s.snapshotStateForRoot(root)
						if rootState != nil {
							if isUntitledDocumentURI(file.relative) {
								name = untitledSnapshotPrefix + file.uri
							}
							rootState.files[name] = importedSnapshotDoc{version: result.Version, text: string(file.replacement)}
						}
						applied = append(applied, file.relative)
					}
				}
				s.workspaceMu.Unlock()
				operations, _ := json.Marshal(ack.Operations)
				return nil, fmt.Errorf("%w; cross-endpoint VS Code batches are not atomic; per-root operations: %s; reconcile indeterminate roots before retrying", applyMixedEditFailure(applied, "VS Code buffers", err), operations)
			}
			vscodeAcks = make(map[string]vscodeApplyFileResult, len(ack.Files))
			for _, result := range ack.Files {
				vscodeAcks[result.Path] = result
			}
			if len(batch) == 1 && len(ack.Files) == 0 {
				vscodeAcks[batch[0].Path] = vscodeApplyFileResult{Path: batch[0].Path, Version: ack.Version, SourceHash: ack.SourceHash}
			}
		}
		for _, file := range openFiles {
			version := file.version + 1
			if file.vscode {
				atomic = false
				ack := vscodeAcks[filepath.ToSlash(file.relative)]
				if ack.Path == "" {
					root := declaredRootContaining(file.path, declaredRoots)
					if isUntitledDocumentURI(file.relative) {
						ack = vscodeAcks["@"+s.declaredRootSelectorFromRoots(root, declaredRoots)+"/"+file.relative]
					} else {
						relative, relErr := filepath.Rel(root, file.path)
						if relErr == nil {
							ack = vscodeAcks["@"+s.declaredRootSelectorFromRoots(root, declaredRoots)+"/"+filepath.ToSlash(relative)]
						}
					}
				}
				version = ack.Version
				// The bridge has already committed this buffer even if local reconciliation fails.
				applied = append(applied, file.relative)
			}
			params, _ := json.Marshal(map[string]any{"textDocument": map[string]any{"uri": file.uri, "version": version}, "contentChanges": []any{map[string]string{"text": string(file.replacement)}}})
			if err := s.workspace.MCPNotifyContext(ctx, "textDocument/didChange", params); err != nil {
				s.workspaceMu.Unlock()
				err = fmt.Errorf("outcome indeterminate: %w", err)
				return nil, applyMixedEditFailure(applied, file.relative, err)
			}
			if file.vscode {
				root := declaredRootContaining(file.path, declaredRoots)
				name := ""
				if isUntitledDocumentURI(file.relative) {
					root, name = s.root, untitledSnapshotPrefix+file.uri
				} else {
					relative, _ := filepath.Rel(root, file.path)
					name = filepath.ToSlash(relative)
				}
				imported := s.snapshotStateForRoot(root)
				imported.files[name] = importedSnapshotDoc{version: version, text: string(file.replacement)}
			} else {
				state.versions[filepath.ToSlash(filepath.Clean(file.path))] = version
			}
			if !file.vscode {
				applied = append(applied, file.relative)
			}
		}
		if openCount != len(pendingFiles) {
			// Keep the authorized workspace-root snapshot locked through disk commits.
			return s.applyMixedSavedFilesLocked(ctx, pendingFiles, applied)
		}
		s.workspaceMu.Unlock()
		result, _ := json.Marshal(map[string]any{"applied": true, "files": applied, "atomic": atomic})
		return structuredResult(string(result)), nil
	}
	// Commit files one by one. Each replacement is atomic, but the set is not:
	// a later filesystem failure is reported with the files already applied.
	// Keep the workspace lock until the replacements finish so workspace-root
	// changes cannot revoke the snapshot that authorized these paths mid-apply.
	applied := make([]string, 0, len(pendingFiles))
	for _, file := range pendingFiles {
		current, err := os.ReadFile(file.path)
		if err != nil {
			s.workspaceMu.Unlock()
			return applyEditFailure(applied, file.relative, err)
		}
		if sourceHash(current) != sourceHash(file.original) {
			s.workspaceMu.Unlock()
			return applyEditFailure(applied, file.relative, fmt.Errorf("source changed before write"))
		}
		tmp, err := os.CreateTemp(filepath.Dir(file.path), ".lugo-edit-*")
		if err != nil {
			s.workspaceMu.Unlock()
			return applyEditFailure(applied, file.relative, err)
		}
		tmpName := tmp.Name()
		if _, err = tmp.Write(file.replacement); err == nil {
			err = tmp.Sync()
		}
		if closeErr := tmp.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Chmod(tmpName, file.mode)
		}
		if err != nil {
			_ = os.Remove(tmpName)
			s.workspaceMu.Unlock()
			return applyEditFailure(applied, file.relative, err)
		}
		// Recheck immediately before replacement to reject ordinary concurrent
		// edits. Filesystem APIs do not provide a portable compare-and-swap rename.
		current, err = os.ReadFile(file.path)
		if err != nil || sourceHash(current) != sourceHash(file.original) {
			_ = os.Remove(tmpName)
			s.workspaceMu.Unlock()
			if err == nil {
				err = fmt.Errorf("source changed before write")
			}
			return applyEditFailure(applied, file.relative, err)
		}
		if err := os.Rename(tmpName, file.path); err != nil {
			_ = os.Remove(tmpName)
			s.workspaceMu.Unlock()
			return applyEditFailure(applied, file.relative, err)
		}
		applied = append(applied, file.relative)
	}
	s.workspaceMu.Unlock()
	if _, err := s.reindex(ctx, nil); err != nil {
		return nil, fmt.Errorf("workspace files applied (%s), but reindex failed: %w", strings.Join(applied, ", "), err)
	}
	result, _ := json.Marshal(map[string]any{"applied": true, "files": applied, "atomic": false})
	return structuredResult(string(result)), nil
}

func applyEditFailure(applied []string, path string, err error) (*mcp.CallToolResult, error) {
	if len(applied) > 0 {
		return nil, fmt.Errorf("apply stopped at %s: %w; already applied files: %s (multi-file edits are not atomic)", path, err, strings.Join(applied, ", "))
	}
	return nil, fmt.Errorf("%s: %w", path, err)
}

func (s *server) applyMixedSavedFilesLocked(ctx context.Context, files []workspacePendingEdit, applied []string) (*mcp.CallToolResult, error) {
	for _, file := range files {
		if file.overlay {
			continue
		}
		resolved, pathErr := s.applyEditPathWithRoots(file.relative, s.declaredRootsLocked())
		if pathErr != nil || filepath.Clean(resolved) != filepath.Clean(file.path) {
			s.workspaceMu.Unlock()
			if pathErr == nil {
				pathErr = fmt.Errorf("mutation path changed before write")
			}
			return applyEditFailure(applied, file.relative, pathErr)
		}
		current, err := os.ReadFile(file.path)
		if err == nil && sourceHash(current) != sourceHash(file.original) {
			err = fmt.Errorf("source changed before write")
		}
		if err == nil {
			var tmp *os.File
			tmp, err = os.CreateTemp(filepath.Dir(file.path), ".lugo-edit-*")
			if err == nil {
				tmpName := tmp.Name()
				if _, err = tmp.Write(file.replacement); err == nil {
					err = tmp.Sync()
				}
				if closeErr := tmp.Close(); err == nil {
					err = closeErr
				}
				if err == nil {
					err = os.Chmod(tmpName, file.mode)
				}
				if err == nil {
					current, readErr := os.ReadFile(file.path)
					if readErr != nil {
						err = readErr
					} else if sourceHash(current) != sourceHash(file.original) {
						err = fmt.Errorf("source changed before write")
					}
				}
				if err == nil {
					err = os.Rename(tmpName, file.path)
				}
				if err != nil {
					_ = os.Remove(tmpName)
				}
			}
		}
		if err != nil {
			s.workspaceMu.Unlock()
			return applyEditFailure(applied, file.relative, err)
		}
		applied = append(applied, file.relative)
	}
	s.workspaceMu.Unlock()
	if _, err := s.reindex(ctx, nil); err != nil {
		return nil, fmt.Errorf("workspace edit outcome: files changed: %s; reindex failed: %w (multi-file edits are not atomic)", strings.Join(applied, ", "), err)
	}
	result, _ := json.Marshal(map[string]any{"applied": true, "files": applied, "atomic": false})
	return structuredResult(string(result)), nil
}

func applyMixedEditFailure(applied []string, path string, err error) error {
	if len(applied) == 0 {
		return fmt.Errorf("%s: %w", path, err)
	}
	return fmt.Errorf("%s: %w; files changed: %s (multi-file edits are not atomic)", path, err, strings.Join(applied, ", "))
}
