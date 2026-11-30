package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/FRFlo/lugo/lsp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// applyEditPath resolves edits inside any declared root and rejects symlink
// components before resolving the final target.
func (s *server) applyEditPath(name string) (string, error) {
	return s.applyEditPathWithRoots(name, s.declaredRoots())
}

// applyEditPathWithRoots resolves against one declared-root snapshot. Callers
// holding workspaceMu can use this helper without recursively locking it.
func (s *server) applyEditPathWithRoots(name string, declaredRoots []string) (string, error) {
	return s.applyEditPathWithRootsMode(name, declaredRoots, false)
}

// applyEditPathWithRootsAllowMissingLeaf resolves the parent of a not-yet-saved
// overlay without granting permission to create a file on disk.
func (s *server) applyEditPathWithRootsAllowMissingLeaf(name string, declaredRoots []string) (string, error) {
	return s.applyEditPathWithRootsMode(name, declaredRoots, true)
}

func (s *server) applyEditPathWithRootsMode(name string, declaredRoots []string, allowMissingLeaf bool) (string, error) {
	root, rel := s.root, name
	if strings.HasPrefix(name, "@") {
		parts := strings.SplitN(filepath.FromSlash(strings.TrimPrefix(filepath.ToSlash(name), "@")), string(filepath.Separator), 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", fmt.Errorf("declared-root path must use @folder/path")
		}
		var found bool
		root, found = s.declaredRootForSelectorFromRoots(parts[0], declaredRoots)
		if !found {
			return "", fmt.Errorf("path does not name a declared workspace folder")
		}
		rel = parts[1]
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
	current := resolvedRoot
	parts := strings.Split(clean, string(filepath.Separator))
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, statErr := os.Lstat(current)
		if statErr != nil {
			if allowMissingLeaf && i == len(parts)-1 && os.IsNotExist(statErr) {
				resolvedParent, parentErr := filepath.EvalSymlinks(filepath.Dir(current))
				if parentErr != nil {
					return "", parentErr
				}
				current = filepath.Join(resolvedParent, filepath.Base(current))
				break
			}
			return "", statErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("mutation path must not contain symbolic links")
		}
	}
	resolved := current
	if info, err := os.Lstat(current); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("mutation path must not contain symbolic links")
		}
		resolved, err = filepath.EvalSymlinks(current)
		if err != nil {
			return "", fmt.Errorf("cannot resolve path in workspace: %w", err)
		}
	} else if !allowMissingLeaf || !os.IsNotExist(err) {
		return "", fmt.Errorf("cannot resolve path in workspace: %w", err)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workspace root")
	}
	return resolved, nil
}

func declaredRootContaining(path string, roots []string) string {
	best := ""
	for _, root := range roots {
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && (best == "" || len(root) > len(best)) {
			best = root
		}
	}
	return best
}

func (s *server) validateDeclaredWorkspaceEdits(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	s.workspaceMu.RLock()
	defer s.workspaceMu.RUnlock()
	return s.validateDeclaredWorkspaceEditsLocked(req, s.declaredRootsLocked())
}

func (s *server) validateDeclaredWorkspaceEditsLocked(req *mcp.CallToolRequest, declaredRoots []string) (*mcp.CallToolResult, error) {
	var args workspaceEditArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	files := append([]workspaceFileEdits(nil), args.Edits...)
	result := map[string]any{"valid": true, "files": []any{}, "errors": []string{}}
	entries := result["files"].([]any)
	errorsFound := result["errors"].([]string)
	seen := map[string]bool{}
	for _, file := range files {
		var err error
		entry := map[string]any{"path": file.Path, "valid": false}
		entries = append(entries, entry)
		var path, uri string
		untitled := isUntitledDocumentURI(file.Path)
		var source []byte
		if untitled {
			var key string
			uri, key, _, err = s.documentReference(file.Path)
			path = key
			if err == nil {
				version, open := s.overlayState().versions[key]
				snapshotDoc, imported := importedUntitledDocument(s, uri)
				if imported {
					open, version = true, snapshotDoc.version
				}
				if !open || file.Version == nil || *file.Version != version {
					err = fmt.Errorf("untitled buffer version mismatch or document is not open")
				} else if doc := s.workspace.Documents[uri]; doc == nil || doc.Tree == nil {
					err = fmt.Errorf("untitled buffer is not indexed")
				} else {
					source = doc.Source()
				}
			}
		} else {
			path, err = s.applyEditPathWithRootsAllowMissingLeaf(file.Path, declaredRoots)
			if err == nil {
				uri = s.workspace.MCPDocumentURI(path)
			}
		}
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
		if untitled {
			// Untitled documents are overlays with no disk backing.
		} else if version, open := s.overlayState().versions[key]; open {
			if file.Version == nil || *file.Version != version {
				errorsFound = append(errorsFound, fmt.Sprintf("%s: open buffer version mismatch", file.Path))
				continue
			}
			doc := s.workspace.Documents[uri]
			if doc == nil || doc.Tree == nil {
				errorsFound = append(errorsFound, fmt.Sprintf("%s: open buffer is not indexed", file.Path))
				continue
			}
			source = doc.Source()
		} else {
			if root := declaredRootContaining(path, declaredRoots); root != "" {
				if rootState := s.snapshotStateForRoot(root); rootState != nil {
					relative, _ := filepath.Rel(root, path)
					if doc, imported := rootState.files[filepath.ToSlash(relative)]; imported {
						if file.Version == nil || *file.Version != doc.version {
							errorsFound = append(errorsFound, fmt.Sprintf("%s: VS Code buffer version mismatch", file.Path))
							continue
						}
						source = []byte(doc.text)
					}
				}
			}
			if source != nil {
				// The imported editor snapshot is authoritative for open buffers.
			} else {
				info, statErr := os.Stat(path)
				if statErr != nil || !info.Mode().IsRegular() {
					if statErr != nil {
						errorsFound = append(errorsFound, fmt.Sprintf("%s: %v", file.Path, statErr))
					} else {
						errorsFound = append(errorsFound, fmt.Sprintf("%s: edit target must be a regular file", file.Path))
					}
					continue
				}
				source, err = os.ReadFile(path)
				if err != nil {
					errorsFound = append(errorsFound, fmt.Sprintf("%s: %v", file.Path, err))
					continue
				}
			}
		}
		hash := sourceHash(source)
		entry["sourceHash"] = hash
		if file.SourceHash == "" || file.SourceHash != hash {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: source is stale or sourceHash is required", file.Path))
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
				located = nil
				break
			}
			located = append(located, locatedEdit{newText: edit.NewText, start: start, end: end, index: i})
		}
		if located == nil {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: edit range ends before it starts", file.Path))
			continue
		}
		sort.Slice(located, func(i, j int) bool {
			if located[i].start != located[j].start {
				return located[i].start < located[j].start
			}
			return located[i].index < located[j].index
		})
		overlap := false
		for i := 1; i < len(located); i++ {
			if located[i].start < located[i-1].end {
				overlap = true
				break
			}
		}
		if overlap {
			errorsFound = append(errorsFound, fmt.Sprintf("%s: overlapping edits", file.Path))
			continue
		}
		entry["valid"], entry["preview"] = true, string(renderEdits(source, located))
	}
	result["files"], result["errors"], result["valid"] = entries, errorsFound, len(errorsFound) == 0
	data, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return structuredResult(string(data)), nil
}

func importedUntitledDocument(s *server, uri string) (importedSnapshotDoc, bool) {
	root, err := canonicalSnapshotRoot(s.root)
	if err != nil {
		return importedSnapshotDoc{}, false
	}
	state := s.snapshotStateForRoot(root)
	if state == nil {
		return importedSnapshotDoc{}, false
	}
	doc, ok := state.files[untitledSnapshotPrefix+uri]
	return doc, ok
}

func importedUntitledVersion(s *server, uri string) int {
	doc, _ := importedUntitledDocument(s, uri)
	return doc.version
}
