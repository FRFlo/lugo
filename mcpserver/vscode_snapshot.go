package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	vscodeSnapshotFormat = "lugo-vscode-sync-v1"
	vscodeSnapshotLimit  = 64 << 20
	vscodeSnapshotFiles  = 10000
)

type vscodeSnapshot struct {
	Format   string                       `json:"format"`
	Root     string                       `json:"root"`
	Revision uint64                       `json:"revision"`
	Files    map[string]vscodeSnapshotDoc `json:"files"`
	Untitled map[string]vscodeSnapshotDoc `json:"untitled,omitempty"`
}

const untitledSnapshotPrefix = "\x00"

type vscodeSnapshotDoc struct {
	Version int    `json:"version"`
	Text    string `json:"text"`
}

type importedSnapshotDoc struct {
	version int
	text    string
}

type vscodeSnapshotState struct {
	mu        sync.Mutex
	requestMu sync.Mutex
	revision  uint64
	files     map[string]importedSnapshotDoc
	secondary map[string]*vscodeSnapshotRootState
}

type vscodeSnapshotRootState struct {
	revision uint64
	files    map[string]importedSnapshotDoc
}

var vscodeSnapshotStates sync.Map // map[*server]*vscodeSnapshotState

func (s *server) snapshotState() *vscodeSnapshotState {
	state, _ := vscodeSnapshotStates.LoadOrStore(s, &vscodeSnapshotState{files: make(map[string]importedSnapshotDoc)})
	return state.(*vscodeSnapshotState)
}

func (s *server) snapshotStateForRoot(root string) *vscodeSnapshotRootState {
	state := s.snapshotState()
	primary, err := canonicalSnapshotRoot(s.root)
	if err != nil {
		return nil
	}
	root, err = canonicalSnapshotRoot(root)
	if err != nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if root == primary {
		return &vscodeSnapshotRootState{revision: state.revision, files: state.files}
	}
	return state.secondary[root]
}

// importVSCodeSnapshot applies a complete editor snapshot before each tool
// request. It only communicates with the existing in-memory LSP workspace.
func (s *server) importVSCodeSnapshot(ctx context.Context) error {
	dir := os.Getenv("LUGO_MCP_SYNC_DIR")
	if dir == "" {
		return nil
	}
	state := s.snapshotState()
	state.mu.Lock()
	defer state.mu.Unlock()
	var dirs map[string]string
	if raw := os.Getenv("LUGO_MCP_SYNC_DIRS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &dirs); err != nil {
			return fmt.Errorf("invalid multi-root snapshot mapping: %w", err)
		}
	}
	if dirs == nil {
		dirs = map[string]string{}
	}
	primary, err := canonicalSnapshotRoot(s.root)
	if err != nil {
		return fmt.Errorf("resolve workspace root: %w", err)
	}
	untitledOwner := primary
	if configuredOwner := os.Getenv("LUGO_MCP_UNTITLED_ROOT"); configuredOwner != "" {
		untitledOwner, err = canonicalSnapshotRoot(configuredOwner)
		if err != nil {
			return fmt.Errorf("invalid untitled workspace owner: %w", err)
		}
	}
	// The legacy variable remains the fallback for standalone MCP clients.
	if _, ok := dirs[primary]; !ok {
		dirs[primary] = dir
	}
	allowed := make(map[string]string)
	for _, folder := range s.declaredRoots() {
		root, err := canonicalSnapshotRoot(folder)
		if err != nil {
			continue
		}
		allowed[root] = root
	}
	if _, ok := allowed[untitledOwner]; !ok {
		return fmt.Errorf("untitled workspace owner is not an explicitly declared workspace folder")
	}
	configured := make(map[string]struct{}, len(dirs))
	for declared, syncDir := range dirs {
		root, err := canonicalSnapshotRoot(declared)
		if err != nil {
			return fmt.Errorf("invalid snapshot root %q: %w", declared, err)
		}
		if _, ok := allowed[root]; !ok {
			return fmt.Errorf("snapshot root is not an explicitly declared workspace folder")
		}
		configured[root] = struct{}{}
		rootState := stateForSnapshotRoot(state, root, root == primary)
		if err := s.importSnapshotRoot(ctx, root, syncDir, rootState, primary == untitledOwner && root == untitledOwner); err != nil {
			return err
		}
		if root == primary {
			state.revision = rootState.revision
		}
	}
	for root, rootState := range state.secondary {
		if _, stillConfigured := configured[root]; !stillConfigured {
			if err := s.importSnapshotRoot(ctx, root, "", rootState, false); err != nil {
				return err
			}
			delete(state.secondary, root)
		}
	}
	return nil
}

func canonicalSnapshotRoot(root string) (string, error) {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

func stateForSnapshotRoot(state *vscodeSnapshotState, root string, primary bool) *vscodeSnapshotRootState {
	if primary {
		return &vscodeSnapshotRootState{revision: state.revision, files: state.files}
	}
	if state.secondary == nil {
		state.secondary = make(map[string]*vscodeSnapshotRootState)
	}
	if state.secondary[root] == nil {
		state.secondary[root] = &vscodeSnapshotRootState{files: make(map[string]importedSnapshotDoc)}
	}
	return state.secondary[root]
}

func (s *server) importSnapshotRoot(ctx context.Context, root, dir string, state *vscodeSnapshotRootState, includeUntitled bool) error {
	var snapshot vscodeSnapshot
	documents := make(map[string]vscodeSnapshotDoc)
	data, err := readVSCodeSnapshot(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(data, &snapshot); err != nil {
			return fmt.Errorf("invalid snapshot JSON: %w", err)
		}
		snapshotRoot, rootErr := canonicalSnapshotRoot(snapshot.Root)
		if rootErr != nil {
			return fmt.Errorf("invalid snapshot root: %w", rootErr)
		}
		if snapshot.Format != vscodeSnapshotFormat || snapshot.Revision == 0 || snapshotRoot != root || snapshot.Files == nil {
			return fmt.Errorf("snapshot format, root, revision, or files is invalid")
		}
		if snapshot.Revision <= state.revision {
			return nil
		}
		if len(snapshot.Files) > vscodeSnapshotFiles {
			return fmt.Errorf("snapshot contains too many files")
		}
		for name, doc := range snapshot.Files {
			if err := s.validateSnapshotDocAt(root, name, doc); err != nil {
				return err
			}
			documents[name] = doc
		}
		if len(snapshot.Untitled) > vscodeSnapshotFiles {
			return fmt.Errorf("snapshot contains too many untitled documents")
		}
		for uri, doc := range snapshot.Untitled {
			if err := validateUntitledSnapshotDoc(uri, doc, s.workspace.MaxFileSize); err != nil {
				return err
			}
			if includeUntitled {
				documents[untitledSnapshotPrefix+uri] = doc
			}
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		state.revision = 0
	}

	// Serialize notifications with the same lock used by direct workspace reads.
	// Release it before calling the LSP request, which has its own serialization.
	s.workspaceMu.Lock()
	changed := false
	blockedByExplicitDocument := false
	stateDocs := state.files
	openState := s.overlayState()
	for name := range stateDocs {
		if _, exists := documents[name]; exists && err == nil {
			continue
		}
		uri := s.snapshotDocumentURI(root, name)
		openKey := snapshotDocumentKey(root, name)
		if _, explicitlyOpen := openState.versions[openKey]; explicitlyOpen {
			delete(stateDocs, name)
			continue
		}
		params, _ := json.Marshal(map[string]any{"textDocument": map[string]string{"uri": uri}})
		if notifyErr := s.workspace.MCPNotifyContext(ctx, "textDocument/didClose", params); notifyErr != nil {
			s.workspaceMu.Unlock()
			return notifyErr
		}
		changed = true
		delete(stateDocs, name)
	}
	if err == nil {
		for name, doc := range documents {
			if _, explicitlyOpen := openState.versions[snapshotDocumentKey(root, name)]; explicitlyOpen {
				blockedByExplicitDocument = true
				continue
			}
			previous, imported := stateDocs[name]
			if imported && previous.text == doc.Text && previous.version == doc.Version {
				continue
			}
			version := doc.Version
			method := "textDocument/didOpen"
			if imported {
				method = "textDocument/didChange"
				if version <= previous.version {
					closeParams, _ := json.Marshal(map[string]any{"textDocument": map[string]string{"uri": s.snapshotDocumentURI(root, name)}})
					if notifyErr := s.workspace.MCPNotifyContext(ctx, "textDocument/didClose", closeParams); notifyErr != nil {
						s.workspaceMu.Unlock()
						return notifyErr
					}
					method = "textDocument/didOpen"
				}
			}
			uri := s.snapshotDocumentURI(root, name)
			var params []byte
			if method == "textDocument/didOpen" {
				params, _ = json.Marshal(map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "lua", "version": version, "text": doc.Text}})
			} else {
				params, _ = json.Marshal(map[string]any{"textDocument": map[string]any{"uri": uri, "version": version}, "contentChanges": []any{map[string]string{"text": doc.Text}}})
			}
			if notifyErr := s.workspace.MCPNotifyContext(ctx, method, params); notifyErr != nil {
				s.workspaceMu.Unlock()
				return notifyErr
			}
			changed = true
			stateDocs[name] = importedSnapshotDoc{version: version, text: doc.Text}
		}
	}
	s.workspaceMu.Unlock()
	if changed {
		s.workspaceMu.Lock()
		if _, reindexErr := s.request(ctx, "lugo/reindex", json.RawMessage(`{}`)); reindexErr != nil {
			s.workspaceMu.Unlock()
			return reindexErr
		}
		s.workspaceMu.Unlock()
	}
	if err == nil && !blockedByExplicitDocument {
		state.revision = snapshot.Revision
	}
	return nil
}

func (s *server) snapshotDocumentURI(root, name string) string {
	if strings.HasPrefix(name, untitledSnapshotPrefix) {
		return strings.TrimPrefix(name, untitledSnapshotPrefix)
	}
	return s.workspace.MCPDocumentURI(filepath.Join(root, filepath.FromSlash(name)))
}

func snapshotDocumentKey(root, name string) string {
	if strings.HasPrefix(name, untitledSnapshotPrefix) {
		return strings.TrimPrefix(name, untitledSnapshotPrefix)
	}
	return filepath.ToSlash(filepath.Clean(filepath.Join(root, filepath.FromSlash(name))))
}

func validateUntitledSnapshotDoc(uri string, doc vscodeSnapshotDoc, maxFileSize int64) error {
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Scheme != "untitled" || (parsed.Opaque == "" && parsed.Path == "") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || len(uri) > 4096 || strings.ContainsAny(uri, "\r\n\x00") {
		return fmt.Errorf("snapshot contains an invalid untitled URI")
	}
	if doc.Version < 0 || !utf8.ValidString(doc.Text) || (maxFileSize > 0 && int64(len(doc.Text)) > maxFileSize) {
		return fmt.Errorf("untitled document has an invalid version, encoding, or size")
	}
	return nil
}

func readVSCodeSnapshot(dir string) ([]byte, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0022 != 0 {
		return nil, fmt.Errorf("snapshot directory must be a private, non-symlink directory")
	}
	file := filepath.Join(dir, "snapshot.json")
	info, err = os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 || info.Size() > vscodeSnapshotLimit {
		return nil, fmt.Errorf("snapshot must be a private regular file within the size limit")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	openedInfo, err := f.Stat()
	if err != nil || !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) {
		return nil, fmt.Errorf("snapshot file changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, vscodeSnapshotLimit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > vscodeSnapshotLimit {
		return nil, fmt.Errorf("snapshot exceeds size limit")
	}
	return data, nil
}

func (s *server) validateSnapshotDoc(name string, doc vscodeSnapshotDoc) error {
	return s.validateSnapshotDocAt(s.root, name, doc)
}

func (s *server) validateSnapshotDocAt(root, name string, doc vscodeSnapshotDoc) error {
	if name == "" || strings.Contains(name, `\`) || filepath.IsAbs(name) || filepath.ToSlash(filepath.Clean(filepath.FromSlash(name))) != name || strings.HasPrefix(name, "../") || name == ".." || !strings.HasSuffix(strings.ToLower(name), ".lua") {
		return fmt.Errorf("snapshot contains an invalid workspace-relative Lua path")
	}
	if doc.Version < 0 || !utf8.ValidString(doc.Text) || (s.workspace.MaxFileSize > 0 && int64(len(doc.Text)) > s.workspace.MaxFileSize) {
		return fmt.Errorf("snapshot document %q has an invalid version, encoding, or size", name)
	}
	path := filepath.Join(root, filepath.FromSlash(name))
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("snapshot document %q: %w", name, err)
	}
	lexical, err := filepath.Abs(path)
	if err != nil || filepath.Clean(lexical) != filepath.Clean(resolved) {
		return fmt.Errorf("snapshot document %q traverses a symlink", name)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("snapshot document %q must be an existing regular file", name)
	}
	return nil
}
