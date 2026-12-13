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
// indexed. Reading contracts walks every document, so the view is cached and
// rebuilt when the index is replaced or after liveWorkspaceTTL.
type liveWorkspace struct {
	s *server

	mu        sync.Mutex
	indexedAt string
	builtAt   time.Time
	resources []live.Resource
	symbols   []live.Symbol
	documents map[string]bool
}

func newLiveWorkspace(s *server) *liveWorkspace { return &liveWorkspace{s: s} }

func (w *liveWorkspace) Root() string { return w.s.root }

func (w *liveWorkspace) Resources() []live.Resource {
	w.refresh()
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]live.Resource(nil), w.resources...)
}

func (w *liveWorkspace) Symbols() []live.Symbol {
	w.refresh()
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]live.Symbol(nil), w.symbols...)
}

func (w *liveWorkspace) ResourceOf(file string) string {
	w.refresh()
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
// either form followed by ":12". Only indexed files resolve.
func (w *liveWorkspace) Resolve(runtimePath string) string {
	w.refresh()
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

func (w *liveWorkspace) refresh() {
	w.s.freshnessMu.Lock()
	indexedAt := w.s.freshness.IndexedAt
	w.s.freshnessMu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.documents != nil && w.indexedAt == indexedAt && time.Since(w.builtAt) < liveWorkspaceTTL {
		return
	}
	roots := w.s.declaredRoots()
	toPath := func(uri string) (string, bool) {
		file, ok := fileURIPath(uri)
		if !ok {
			return "", false
		}
		return w.s.workspaceRelative(file, roots)
	}

	w.s.workspaceMu.RLock()
	documents := make(map[string]bool, len(w.s.workspace.Documents))
	for uri := range w.s.workspace.Documents {
		if file, ok := toPath(uri); ok {
			documents[file] = true
		}
	}
	var resources []live.Resource
	if graph := w.s.workspace.FiveMResourceGraph; graph != nil {
		for name, node := range graph.ByName {
			if node == nil || node.Resource == nil {
				continue
			}
			if dir, ok := toPath(node.RootURI); ok {
				resources = append(resources, live.Resource{Name: name, Path: dir, Dependencies: append([]string(nil), node.Dependencies...)})
			}
		}
	}
	snapshot := w.s.workspace.MCPFiveMContracts()
	w.s.workspaceMu.RUnlock()
	sort.Slice(resources, func(i, j int) bool { return resources[i].Name < resources[j].Name })

	symbols := make([]live.Symbol, 0, len(snapshot.Symbols))
	for _, symbol := range snapshot.Symbols {
		file, ok := toPath(symbol.Location.URI)
		if !ok {
			continue
		}
		symbols = append(symbols, live.Symbol{
			Kind: string(symbol.Kind), Name: symbol.Name, Direction: string(symbol.Direction), Profile: symbol.Profile.String(),
			Resource: resourceOf(resources, file), File: file, Line: int(symbol.Location.Range.Start.Line) + 1,
		})
	}
	w.resources, w.symbols, w.documents = resources, symbols, documents
	w.indexedAt, w.builtAt = indexedAt, time.Now()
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
