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

// graphNUIXHRBindings accepts only locally constructed, unaliased requests.
func graphNUIXHRBindings(tokens []graphForeignToken) map[string]bool {
	candidates := map[string]int{}
	for i, token := range tokens {
		if token.literal || token.value != "XMLHttpRequest" {
			continue
		}
		if i < 1 || tokens[i-1].value != "new" {
			return nil
		}
		if i >= 4 && (tokens[i-4].value == "const" || tokens[i-4].value == "let" || tokens[i-4].value == "var") && !tokens[i-3].literal && tokens[i-2].value == "=" && i+2 < len(tokens) && tokens[i+1].value == "(" && tokens[i+2].value == ")" {
			candidates[tokens[i-3].value]++
		}
	}
	valid := map[string]bool{}
	for name, count := range candidates {
		if name != "" && count == 1 {
			valid[name] = true
		}
	}
	for i, token := range tokens {
		if token.literal || !valid[token.value] {
			continue
		}
		declaration := i > 0 && (tokens[i-1].value == "const" || tokens[i-1].value == "let" || tokens[i-1].value == "var") && i+3 < len(tokens) && tokens[i+1].value == "=" && tokens[i+2].value == "new" && tokens[i+3].value == "XMLHttpRequest"
		member := (i == 0 || tokens[i-1].value != ".") && i+2 < len(tokens) && tokens[i+1].value == "."
		if member && tokens[i+2].value == "open" && (i+3 >= len(tokens) || tokens[i+3].value != "(") {
			member = false
		}
		if !declaration && !member {
			delete(valid, token.value)
		}
	}
	return valid
}

// graphNUIAjaxURL finds a single top-level url property in an AJAX options object.
func graphNUIAjaxURL(tokens []graphForeignToken, start int) int {
	if start >= len(tokens) || tokens[start].value != "{" {
		return -1
	}
	depth, found := 0, -1
	for i := start; i < len(tokens); i++ {
		token := tokens[i]
		if !token.literal && depth == 1 && token.value == "}" {
			return found
		}
		if depth == 1 && i > start && (tokens[i-1].value == "{" || tokens[i-1].value == ",") {
			// Spread and computed properties may replace the URL at runtime.
			if !token.literal && (token.value == "." || token.value == "[") {
				return -1
			}
			if !token.literal && (token.value == "get" || token.value == "set") && i+1 < len(tokens) && (tokens[i+1].value == "url" || tokens[i+1].value == "[") {
				return -1
			}
			if token.value == "url" {
				if found >= 0 || i+2 >= len(tokens) || tokens[i+1].value != ":" {
					return -1
				}
				found = i + 2
			}
		}
		if token.literal {
			continue
		}
		switch token.value {
		case "{", "[", "(":
			depth++
		case "}", "]", ")":
			depth--
			if depth <= 0 {
				return -1
			}
		}
	}
	return -1
}

// graphNUIFacts recognizes literal callback URLs used by browser-side code.
// Hostnames containing dots, ports, credentials, or query-only paths are not
// resource names and are left out of the resource graph.
func graphNUIFacts(source string) []graphNUIFact {
	tokens := graphForeignTokens(source)
	bindings := graphLiteralBindings(tokens)
	xhrBindings := graphNUIXHRBindings(tokens)
	var facts []graphNUIFact
	for i := 0; i+2 < len(tokens); i++ {
		name := tokens[i].value
		call := name == "fetch" && (i == 0 || tokens[i-1].value != "." || i > 1 && tokens[i-2].value == "window")
		call = call || name == "post" && i >= 2 && tokens[i-1].value == "." && (tokens[i-2].value == "$" || tokens[i-2].value == "axios")
		ajax := name == "ajax" && i >= 2 && tokens[i-1].value == "." && (tokens[i-2].value == "$" || tokens[i-2].value == "jQuery")
		xhr := name == "open" && i >= 2 && tokens[i-1].value == "." && xhrBindings[tokens[i-2].value]
		if (!call && !ajax && !xhr) || i+3 >= len(tokens) || tokens[i+1].value != "(" {
			continue
		}
		arg := i + 2
		if xhr {
			if i+4 >= len(tokens) || !tokens[i+2].literal || tokens[i+3].value != "," {
				continue
			}
			arg = i + 4
		}
		if ajax {
			arg = graphNUIAjaxURL(tokens, arg)
			if arg < 0 {
				continue
			}
		}
		if arg+1 >= len(tokens) {
			continue
		}
		endsArgument := func(token graphForeignToken) bool {
			return token.value == "," || token.value == ")" || ajax && token.value == "}"
		}
		argument := tokens[arg]
		if argument.literal && (argument.value == "https://" || argument.value == "http://") && arg+7 < len(tokens) && tokens[arg+1].value == "+" && tokens[arg+2].value == "GetParentResourceName" && tokens[arg+3].value == "(" && tokens[arg+4].value == ")" && tokens[arg+5].value == "+" && tokens[arg+6].literal && endsArgument(tokens[arg+7]) {
			path := tokens[arg+6].value
			if parsed, err := url.Parse(path); err == nil && strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") && parsed.RawQuery == "" && parsed.Fragment == "" && parsed.Path != "/" {
				facts = append(facts, graphNUIFact{path: parsed.EscapedPath(), start: tokens[i].start, end: tokens[i].end})
			}
			continue
		}
		_, staticArg := bindings[argument.value]
		if !argument.literal && !staticArg {
			if !endsArgument(tokens[arg+1]) {
				continue
			}
			if argument.end > argument.start && argument.end <= len(source) {
				if match := graphNUIParentTemplate.FindStringSubmatch(source[argument.start:argument.end]); match != nil {
					facts = append(facts, graphNUIFact{path: match[1], start: tokens[i].start, end: tokens[i].end})
				}
			}
			continue
		}
		value, end, ok := graphStringExpression(tokens, arg, bindings)
		if !ok || end >= len(tokens) || !endsArgument(tokens[end]) {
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
