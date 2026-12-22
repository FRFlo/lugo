package mcpserver

import (
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

// liveWorkspaceTTL bounds how stale the cached index view can be when the
// editor overlay changes without a reindex.
const liveWorkspaceTTL = 5 * time.Second

// liveWorkspace gives live control the resources and contracts Lugo already
// indexed. Views are cached, and rebuilt when the index is replaced or after
// liveWorkspaceTTL. Reading contracts walks every document and NUI asset, which
// takes seconds, so paths are kept apart: the reader of the server console
// resolves them, and FXServer stops running while its output is not read.
type liveWorkspace struct {
	s *server

	mu        sync.Mutex // never held while waiting for the index
	paths     viewAge
	resources []live.Resource
	documents map[string]bool

	symbolsMu  sync.Mutex
	symbolsAge viewAge
	symbols    []live.Symbol
}

// viewAge tells which index a view was built from, and when.
type viewAge struct {
	indexedAt string
	builtAt   time.Time
}

func (a viewAge) fresh(indexedAt string) bool {
	return !a.builtAt.IsZero() && a.indexedAt == indexedAt && time.Since(a.builtAt) < liveWorkspaceTTL
}

func newLiveWorkspace(s *server) *liveWorkspace { return &liveWorkspace{s: s} }

func (w *liveWorkspace) Root() string { return w.s.root }

func (w *liveWorkspace) Resources() []live.Resource {
	w.refreshPaths(true)
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]live.Resource(nil), w.resources...)
}

func (w *liveWorkspace) Symbols() []live.Symbol {
	w.symbolsMu.Lock()
	defer w.symbolsMu.Unlock()
	if indexedAt := w.indexedAt(); !w.symbolsAge.fresh(indexedAt) {
		w.symbols = w.readSymbols()
		w.symbolsAge = viewAge{indexedAt, time.Now()}
	}
	return append([]live.Symbol(nil), w.symbols...)
}

func (w *liveWorkspace) ResourceOf(file string) string {
	w.refreshPaths(true)
	w.mu.Lock()
	defer w.mu.Unlock()
	return resourceOf(w.resources, file)
}

func resourceOf(resources []live.Resource, file string) string {
	file = path.Clean(filepath.ToSlash(file))
	best, name := -1, ""
	for _, resource := range resources {
		root := path.Clean(resource.Path)
		if (root == "." || file == root || strings.HasPrefix(file, root+"/")) && len(root) > best {
			best, name = len(root), resource.Name
		}
	}
	return name
}

// Resolve accepts "@garage/client/main.lua", "garage/client/main.lua" and
// either form followed by ":12". Only indexed files resolve. It never waits for
// an indexing in progress: it then uses the previous view.
func (w *liveWorkspace) Resolve(runtimePath string) string {
	w.refreshPaths(false)
	w.mu.Lock()
	defer w.mu.Unlock()
	file := filepath.ToSlash(runtimePath)
	if colon := strings.LastIndexByte(file, ':'); colon > 0 && strings.Trim(file[colon+1:], "0123456789") == "" {
		file = file[:colon]
	}
	if w.documents[path.Clean(file)] {
		return path.Clean(file)
	}
	name, rest, found := strings.Cut(strings.TrimPrefix(file, "@"), "/")
	if !found {
		return ""
	}
	for _, resource := range w.resources {
		if resource.Name != name {
			continue
		}
		if candidate := path.Join(resource.Path, rest); w.documents[candidate] {
			return candidate
		}
	}
	return ""
}

func (w *liveWorkspace) indexedAt() string {
	w.s.freshnessMu.Lock()
	defer w.s.freshnessMu.Unlock()
	return w.s.freshness.IndexedAt
}

func (w *liveWorkspace) toPath(uri string, roots []string) (string, bool) {
	file, ok := fileURIPath(uri)
	if !ok {
		return "", false
	}
	return w.s.workspaceRelative(file, roots)
}

// refreshPaths rebuilds the resources and documents when they are stale.
// Without wait it leaves them as they are while the index is being replaced.
func (w *liveWorkspace) refreshPaths(wait bool) {
	indexedAt := w.indexedAt()
	w.mu.Lock()
	fresh := w.paths.fresh(indexedAt)
	w.mu.Unlock()
	if fresh {
		return
	}
	if wait {
		w.s.workspaceMu.RLock()
	} else if !w.s.workspaceMu.TryRLock() {
		return
	}
	roots := w.s.declaredRootsLocked()
	documents := make(map[string]bool, len(w.s.workspace.Documents))
	for uri := range w.s.workspace.Documents {
		if file, ok := w.toPath(uri, roots); ok {
			documents[file] = true
		}
	}
	var resources []live.Resource
	if graph := w.s.workspace.FiveMResourceGraph; graph != nil {
		for name, node := range graph.ByName {
			if node == nil || node.Resource == nil {
				continue
			}
			if dir, ok := w.toPath(node.RootURI, roots); ok {
				resources = append(resources, live.Resource{Name: name, Path: dir, Dependencies: append([]string(nil), node.Dependencies...)})
			}
		}
	}
	w.s.workspaceMu.RUnlock()
	sort.Slice(resources, func(i, j int) bool { return resources[i].Name < resources[j].Name })
	w.mu.Lock()
	w.resources, w.documents, w.paths = resources, documents, viewAge{indexedAt, time.Now()}
	w.mu.Unlock()
}

// readSymbols is slow on a large workspace.
func (w *liveWorkspace) readSymbols() []live.Symbol {
	resources, roots := w.Resources(), w.s.declaredRoots()
	w.s.workspaceMu.RLock()
	snapshot := w.s.workspace.MCPFiveMContracts()
	w.s.workspaceMu.RUnlock()
	symbols := make([]live.Symbol, 0, len(snapshot.Symbols))
	for _, symbol := range snapshot.Symbols {
		file, ok := w.toPath(symbol.Location.URI, roots)
		if !ok {
			continue
		}
		symbols = append(symbols, live.Symbol{
			Kind: string(symbol.Kind), Name: symbol.Name, Direction: string(symbol.Direction), Profile: symbol.Profile.String(),
			Resource: resourceOf(resources, file), File: file, Line: int(symbol.Location.Range.Start.Line) + 1,
		})
	}
	return symbols
}

// workspaceRelative maps an absolute file to the path form used by every other
// tool: relative to the primary root, or @folder/... for another declared root.
func (s *server) workspaceRelative(file string, roots []string) (string, bool) {
	for _, root := range roots {
		rel, err := filepath.Rel(root, file)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		if filepath.Clean(root) == filepath.Clean(s.root) {
			return filepath.ToSlash(rel), true
		}
		return filepath.ToSlash(filepath.Join("@"+s.declaredRootSelectorFromRoots(root, roots), rel)), true
	}
	return "", false
}

func fileURIPath(uri string) (string, bool) {
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Scheme != "file" {
		return "", false
	}
	file := filepath.FromSlash(parsed.Path)
	if len(file) >= 3 && file[0] == filepath.Separator && file[2] == ':' {
		file = file[1:]
	}
	return file, true
}
