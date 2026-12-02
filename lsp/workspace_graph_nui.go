package lsp

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var graphNUIParentTemplate = regexp.MustCompile("^`https?://\\$\\{\\s*GetParentResourceName\\(\\)\\s*\\}(/[-A-Za-z0-9_:/]+)`$")

type graphNUIFact struct {
	resource, path string
	start, end     int
}

// graphNUIFacts recognizes literal callback URLs used by browser-side code.
// Hostnames containing dots, ports, credentials, or query-only paths are not
// resource names and are left out of the resource graph.
func graphNUIFacts(source string) []graphNUIFact {
	tokens := graphForeignTokens(source)
	bindings := graphLiteralBindings(tokens)
	var facts []graphNUIFact
	for i := 0; i+2 < len(tokens); i++ {
		name := tokens[i].value
		call := name == "fetch" && (i == 0 || tokens[i-1].value != "." || i > 1 && tokens[i-2].value == "window")
		call = call || name == "post" && i >= 2 && tokens[i-1].value == "." && (tokens[i-2].value == "$" || tokens[i-2].value == "axios")
		if !call || i+3 >= len(tokens) || tokens[i+1].value != "(" {
			continue
		}
		argument := tokens[i+2]
		if argument.literal && (argument.value == "https://" || argument.value == "http://") && i+9 < len(tokens) && tokens[i+3].value == "+" && tokens[i+4].value == "GetParentResourceName" && tokens[i+5].value == "(" && tokens[i+6].value == ")" && tokens[i+7].value == "+" && tokens[i+8].literal && (tokens[i+9].value == "," || tokens[i+9].value == ")") {
			path := tokens[i+8].value
			if parsed, err := url.Parse(path); err == nil && strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") && parsed.RawQuery == "" && parsed.Fragment == "" && parsed.Path != "/" {
				facts = append(facts, graphNUIFact{path: parsed.EscapedPath(), start: tokens[i].start, end: tokens[i].end})
			}
			continue
		}
		_, staticArg := bindings[argument.value]
		if !argument.literal && !staticArg {
			if tokens[i+3].value != "," && tokens[i+3].value != ")" {
				continue
			}
			if argument.end > argument.start && argument.end <= len(source) {
				if match := graphNUIParentTemplate.FindStringSubmatch(source[argument.start:argument.end]); match != nil {
					facts = append(facts, graphNUIFact{path: match[1], start: tokens[i].start, end: tokens[i].end})
				}
			}
			continue
		}
		value, end, ok := graphStringExpression(tokens, i+2, bindings)
		if !ok || end >= len(tokens) || (tokens[end].value != "," && tokens[end].value != ")") {
			continue
		}
		parsed, err := url.Parse(value)
		if err != nil || parsed.Scheme != "https" && parsed.Scheme != "http" || parsed.User != nil || parsed.Port() != "" || parsed.Hostname() == "" || strings.Contains(parsed.Hostname(), ".") || parsed.Path == "" || parsed.Path == "/" {
			continue
		}
		facts = append(facts, graphNUIFact{resource: parsed.Hostname(), path: parsed.EscapedPath(), start: tokens[i].start, end: tokens[i].end})
	}
	return facts
}

// graphNUIScripts limits HTML analysis to script elements, leaving markup,
// comments and remote asset URLs out of the JavaScript token stream.
func graphNUIScripts(source string, html bool) []graphNUIFact {
	if !html {
		return graphNUIFacts(source)
	}
	lower := strings.ToLower(source)
	var out []graphNUIFact
	for pos := 0; pos < len(source); {
		start := strings.Index(lower[pos:], "<script")
		comment := strings.Index(lower[pos:], "<!--")
		if comment >= 0 && (start < 0 || comment < start) {
			end := strings.Index(lower[pos+comment+4:], "-->")
			if end < 0 {
				break
			}
			pos += comment + 4 + end + 3
			continue
		}
		if start < 0 {
			break
		}
		start += pos
		if start+7 < len(lower) && lower[start+7] != '>' && lower[start+7] != ' ' && lower[start+7] != '\t' && lower[start+7] != '\n' && lower[start+7] != '\r' {
			pos = start + 7
			continue
		}
		begin := strings.IndexByte(lower[start:], '>')
		if begin < 0 {
			break
		}
		begin += start + 1
		end := strings.Index(lower[begin:], "</script")
		if end < 0 {
			break
		}
		end += begin
		for _, fact := range graphNUIFacts(source[begin:end]) {
			fact.start += begin
			fact.end += begin
			out = append(out, fact)
		}
		pos = end + 8
	}
	return out
}

// graphNUIFiles scans only UI assets declared by a resource, never following
// symlinks or reading paths outside the resource directory.
func (s *Server) graphNUIFiles(node *FiveMResourceGraphNode, overlays map[string]string, visit func(string, string, bool)) {
	if node == nil || node.Resource == nil {
		return
	}
	root := filepath.Clean(s.uriToPath(node.RootURI))
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	patterns := map[string]bool{}
	add := func(p string) {
		p = normalizeFiveMAssetPath(p)
		if p == "" || fiveMAssetPathTraversal(p) || strings.HasPrefix(p, "@") || strings.Contains(p, "://") {
			return
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext != "" && ext != ".html" && ext != ".htm" && ext != ".js" && ext != ".ts" && ext != ".jsx" && ext != ".tsx" && ext != ".vue" && !strings.ContainsAny(ext, "*?") {
			return
		}
		patterns[p] = true
	}
	add(node.Resource.UIPage)
	if node.Resource.Manifest != nil {
		for _, entry := range node.Resource.Manifest.Entries {
			if entry.EmittedName == "file" && !entry.LoaderInjected && !entry.ReservedKey {
				add(entry.Value)
			}
		}
	}
	if len(patterns) == 0 {
		return
	}
	seen := map[string]bool{}
	read := func(path string) {
		if seen[path] {
			return
		}
		seen[path] = true
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".html" && ext != ".htm" && ext != ".js" && ext != ".ts" && ext != ".jsx" && ext != ".tsx" && ext != ".vue" {
			return
		}
		if source, ok := s.graphReadSource(root, path, overlays); ok {
			visit(path, source, ext == ".html" || ext == ".htm" || ext == ".vue")
		}
	}
	var globs []string
	for pattern := range patterns {
		if fiveMAssetIsGlob(pattern) {
			globs = append(globs, pattern)
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(pattern))
		read(path)
	}
	if len(globs) == 0 {
		return
	}
	for path := range overlays {
		if !pathWithinDirectory(path, root) {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		for _, pattern := range globs {
			if fiveMAssetMatchGlob(pattern, filepath.ToSlash(rel)) {
				read(path)
				break
			}
		}
	}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path != root && s.isIgnored(path, d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".html" && ext != ".htm" && ext != ".js" && ext != ".ts" && ext != ".jsx" && ext != ".tsx" && ext != ".vue" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		for _, pattern := range globs {
			if fiveMAssetMatchGlob(pattern, filepath.ToSlash(rel)) {
				read(path)
				break
			}
		}
		return nil
	})
}
