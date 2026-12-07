package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/FRFlo/lugo/ast"
)

type graphForeignFact struct {
	kind, name, detail string
	start, end         int
}
type graphForeignToken struct {
	value      string
	literal    bool
	start, end int
}

// graphForeignTokens extracts identifiers and static strings while skipping
// comments and dynamic templates; the graph never executes workspace code.
func graphForeignTokens(src string) []graphForeignToken {
	var out []graphForeignToken
	for i := 0; i < len(src); {
		start := i
		c := src[i]
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			if i+1 < len(src) {
				i += 2
			} else {
				i = len(src)
			}
			continue
		}
		if c == '@' && i+1 < len(src) && src[i+1] == '"' {
			i += 2
			var b strings.Builder
			closed := false
			for i < len(src) {
				if src[i] == '"' {
					if i+1 < len(src) && src[i+1] == '"' {
						b.WriteByte('"')
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				b.WriteByte(src[i])
				i++
			}
			if closed {
				out = append(out, graphForeignToken{value: b.String(), literal: true, start: start, end: i})
			} else {
				out = append(out, graphForeignToken{})
			}
			continue
		}
		if c == '/' && (len(out) == 0 || out[len(out)-1].value == "=" || out[len(out)-1].value == "(" || out[len(out)-1].value == ":" || out[len(out)-1].value == "," || out[len(out)-1].value == "return") {
			j, inClass := i+1, false
			for j < len(src) && src[j] != '\n' {
				if src[j] == '\\' && j+1 < len(src) {
					j += 2
					continue
				}
				if src[j] == '[' {
					inClass = true
				}
				if src[j] == ']' {
					inClass = false
				}
				if src[j] == '/' && !inClass {
					break
				}
				j++
			}
			if j < len(src) && src[j] == '/' {
				i = j + 1
				out = append(out, graphForeignToken{})
				continue
			}
		}
		if c == '\'' || c == '"' || c == '`' {
			quote := c
			i++
			var b strings.Builder
			valid := true
			closed := false
			for i < len(src) {
				c = src[i]
				i++
				if c == quote {
					closed = true
					break
				}
				if quote == '`' && c == '$' && i < len(src) && src[i] == '{' {
					valid = false
				}
				if c == '\\' {
					if i >= len(src) {
						valid = false
						break
					}
					next := src[i]
					i++
					switch next {
					case '\\', '\'', '"', '`':
						b.WriteByte(next)
					case 'n':
						b.WriteByte('\n')
					case 'r':
						b.WriteByte('\r')
					case 't':
						b.WriteByte('\t')
					default:
						valid = false
					}
				} else {
					b.WriteByte(c)
				}
			}
			if valid && closed {
				out = append(out, graphForeignToken{value: b.String(), literal: true, start: start, end: i})
			} else {
				out = append(out, graphForeignToken{start: start, end: i})
			}
			continue
		}
		if c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			i++
			for i < len(src) {
				c = src[i]
				if !(c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
					break
				}
				i++
			}
			out = append(out, graphForeignToken{value: src[start:i], start: start, end: i})
			continue
		}
		if !unicode.IsSpace(rune(c)) {
			out = append(out, graphForeignToken{value: string(c), start: start, end: i + 1})
		}
		i++
	}
	return out
}

// graphLiteralBindings accepts an unambiguous single-use const initialized
// entirely from literals. Repeated names or escaped identifiers are ignored.
func graphLiteralBindings(tokens []graphForeignToken) map[string]string {
	counts := map[string]int{}
	for _, token := range tokens {
		if !token.literal {
			if token.value == "\\" {
				return nil
			}
			counts[token.value]++
		}
	}
	bindings := map[string]string{}
	for i := 0; i+3 < len(tokens); i++ {
		if tokens[i].value != "const" || tokens[i+1].literal || tokens[i+1].value == "" || tokens[i+2].value != "=" || counts[tokens[i+1].value] != 2 {
			continue
		}
		value, end, ok := graphStringExpression(tokens, i+3, nil)
		if ok && end < len(tokens) && (tokens[end].value == ";" || tokens[end].value == ",") {
			bindings[tokens[i+1].value] = value
		}
	}
	return bindings
}

// graphStringExpression resolves literal strings and safe const bindings joined with +.
func graphStringExpression(tokens []graphForeignToken, start int, bindings map[string]string) (string, int, bool) {
	value := func(token graphForeignToken) (string, bool) {
		if token.literal {
			return token.value, true
		}
		value, ok := bindings[token.value]
		return value, ok
	}
	if start >= len(tokens) {
		return "", start, false
	}
	first, ok := value(tokens[start])
	if !ok {
		return "", start, false
	}
	var out strings.Builder
	out.WriteString(first)
	next := start + 1
	for next < len(tokens) && tokens[next].value == "+" {
		if next+1 >= len(tokens) {
			return "", next, false
		}
		part, ok := value(tokens[next+1])
		if !ok {
			return "", next, false
		}
		out.WriteString(part)
		next += 2
	}
	return out.String(), next, true
}

func graphForeignFacts(src string) []graphForeignFact {
	tokens := graphForeignTokens(src)
	bindings := graphLiteralBindings(tokens)
	var out []graphForeignFact
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.literal || t.value == "" {
			continue
		}
		if (t.value == "exports" || t.value == "Exports") && (i == 0 || tokens[i-1].value != ".") && i+2 < len(tokens) {
			target, next := "", 0
			if tokens[i+1].value == "." && !tokens[i+2].literal && tokens[i+2].value != "" {
				target, next = tokens[i+2].value, i+3
			}
			if tokens[i+1].value == "[" {
				if value, end, ok := graphStringExpression(tokens, i+2, bindings); ok && end < len(tokens) && tokens[end].value == "]" {
					target, next = value, end+1
				}
			}
			// CommonJS assigns exports.name; FiveM invokes a member of the target resource.
			members := 0
			member := ""
			for next > 0 && next < len(tokens) {
				if next+1 < len(tokens) && tokens[next].value == "." && !tokens[next+1].literal && tokens[next+1].value != "" {
					if members == 0 {
						member = tokens[next+1].value
					}
					next += 2
					members++
					continue
				}
				if tokens[next].value == "[" {
					depth, end := 0, -1
					for j := next; j < len(tokens); j++ {
						switch tokens[j].value {
						case "[":
							depth++
						case "]":
							depth--
							if depth == 0 {
								end = j
							}
						}
						if end >= 0 {
							break
						}
					}
					if end <= next+1 {
						break
					}
					if members == 0 {
						if value, last, ok := graphStringExpression(tokens, next+1, bindings); ok && last == end {
							member = value
						}
					}
					next = end + 1
					members++
					continue
				}
				break
			}
			if target != "" && members > 0 && next < len(tokens) && tokens[next].value == "(" {
				out = append(out, graphForeignFact{kind: "export", name: target, detail: member, start: t.start, end: t.end})
			}
		}
		if t.value == "EventHandlers" && i+2 < len(tokens) && tokens[i+1].value == "[" {
			if value, end, ok := graphStringExpression(tokens, i+2, bindings); ok && end+2 < len(tokens) && tokens[end].value == "]" && tokens[end+1].value == "+" && tokens[end+2].value == "=" {
				out = append(out, graphForeignFact{kind: "handlerNet", name: value, start: t.start, end: t.end})
			}
		}
		frameworkCallback := t.value == "TriggerServerCallback" || t.value == "RegisterServerCallback"
		if i >= 4 && tokens[i-4].value == "QBCore" && tokens[i-3].value == "." && tokens[i-2].value == "Functions" && tokens[i-1].value == "." {
			frameworkCallback = t.value == "TriggerCallback" || t.value == "CreateCallback" || t.value == "TriggerClientCallback" || t.value == "CreateClientCallback"
		}
		if i >= 4 && tokens[i-4].value == "lib" && tokens[i-3].value == "." && tokens[i-2].value == "callback" && tokens[i-1].value == "." {
			frameworkCallback = t.value == "await" || t.value == "register"
		}
		if i+2 >= len(tokens) || tokens[i+1].value != "(" || (i > 0 && tokens[i-1].value == "." && !(i > 1 && tokens[i-2].value == "API") && !frameworkCallback) {
			continue
		}
		arg := i + 2
		_, staticArg := bindings[tokens[arg].value]
		if t.value == "TriggerClientEvent" && !tokens[arg].literal && !staticArg {
			depth := 0
			for j := arg; j < len(tokens); j++ {
				switch tokens[j].value {
				case "(", "[", "{":
					depth++
				case ")", "]", "}":
					if depth == 0 {
						j = len(tokens)
						continue
					}
					depth--
				case ",":
					if depth == 0 {
						arg = j + 1
						j = len(tokens)
					}
				}
			}
		}
		value, end, ok := graphStringExpression(tokens, arg, bindings)
		if !ok || end >= len(tokens) || (tokens[end].value != "," && tokens[end].value != ")") {
			continue
		}
		kind := ""
		switch t.value {
		case "emit", "TriggerEvent":
			kind = "trigger"
		case "emitNet", "TriggerLatentServerEvent", "TriggerLatentClientEvent":
			if t.value == "TriggerLatentServerEvent" {
				kind = "triggerServer"
			} else if t.value == "TriggerLatentClientEvent" {
				kind = "triggerClient"
			} else {
				kind = "triggerNet"
			}
		case "TriggerServerEvent":
			kind = "triggerServer"
		case "TriggerClientEvent":
			kind = "triggerClient"
		case "on", "AddEventHandler":
			kind = "handler"
		case "onNet", "RegisterNetEvent", "EventHandler", "EventHandlerAttribute":
			kind = "handlerNet"
		case "TriggerServerCallback":
			kind = "triggerCallback"
		case "RegisterServerCallback":
			kind = "handlerCallback"
		case "TriggerCallback":
			kind = "callbackTriggerServer"
		case "CreateCallback":
			kind = "callbackRegisterServer"
		case "TriggerClientCallback":
			kind = "callbackTriggerClient"
		case "CreateClientCallback":
			kind = "callbackRegisterClient"
		case "await":
			kind = "callbackAwait"
		case "register":
			kind = "callbackRegister"
		case "GetConvar", "GetConvarBool", "GetConvarInt", "GetConvarFloat":
			kind = "convarRead"
		case "SetConvar", "SetConvarReplicated", "SetConvarServerInfo":
			kind = "convarWrite"
		case "GetResourceState", "GetResourcePath", "GetResourceMetadata", "GetNumResourceMetadata", "LoadResourceFile", "SaveResourceFile", "StartResource", "StopResource":
			kind = "resource:" + t.value
		}
		if kind != "" && value != "" {
			out = append(out, graphForeignFact{kind: kind, name: value, start: t.start, end: t.end})
		}
	}
	return out
}

// graphForeignScripts visits only resource runtime scripts named by manifests.
// Symlinks and paths outside a resource are never followed.
func (s *Server) graphForeignScripts(node *FiveMResourceGraphNode, overlays map[string]string, visit func(string, string, FileEnv)) {
	if node == nil || node.Resource == nil {
		return
	}
	type scriptPattern struct {
		root, pattern string
		env           FileEnv
	}
	patterns := map[scriptPattern]bool{}
	for index, group := range [][]FiveMResourceGraphExpansion{node.ClientEntries, node.ServerEntries, node.SharedEntries} {
		env := []FileEnv{EnvClient, EnvServer, EnvShared}[index]
		for _, entry := range group {
			if entry.Entry != nil && entry.Entry.EmittedName == "file" {
				continue
			}
			resourceRoot, p := node.RootURI, entry.Pattern
			if entry.Kind == FiveMResourceGraphExpansionInclude {
				if s.FiveMResourceGraph == nil {
					continue
				}
				resource := s.FiveMResourceGraph.Resolve(entry.IncludeResource)
				if resource == nil {
					continue
				}
				resourceRoot, p = resource.RootURI, entry.IncludePath
			} else if entry.Kind != FiveMResourceGraphExpansionLocal {
				continue
			}
			root := filepath.Clean(s.uriToPath(resourceRoot))
			if real, err := filepath.EvalSymlinks(root); err == nil {
				root = real
			}
			p = normalizeFiveMAssetPath(p)
			if p == "" || fiveMAssetPathTraversal(p) {
				continue
			}
			ext := strings.ToLower(filepath.Ext(p))
			if ext != "" && ext != ".js" && ext != ".ts" && ext != ".cs" && ext != ".dll" && !strings.ContainsAny(ext, "*?") {
				continue
			}
			patterns[scriptPattern{root, p, env}] = true
		}
	}
	if len(patterns) == 0 {
		return
	}
	type scriptPath struct {
		path string
		env  FileEnv
	}
	seen := map[scriptPath]bool{}
	read := func(root, path string, env FileEnv) {
		key := scriptPath{path, env}
		if seen[key] {
			return
		}
		seen[key] = true
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".js" && ext != ".ts" && ext != ".cs" && ext != ".dll" {
			return
		}
		if ext == ".dll" {
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				return
			}
			if info.Size() > 16<<20 || s.MaxFileSize > 0 && info.Size() > s.MaxFileSize {
				if !pathWithinDirectory(path, root) || s.isIgnored(path, filepath.Base(path)) {
					return
				}
				for dir := filepath.Dir(path); dir != root && pathWithinDirectory(dir, root); dir = filepath.Dir(dir) {
					if s.isIgnored(dir, filepath.Base(dir)) {
						return
					}
				}
				if real, err := filepath.EvalSymlinks(path); err != nil || real != path {
					return
				}
				visit(path, "", env)
				return
			}
		}
		if source, ok := s.graphReadSource(root, path, overlays); ok {
			visit(path, source, env)
		}
	}
	for item := range patterns {
		root, pattern, env := item.root, item.pattern, item.env
		if !fiveMAssetIsGlob(pattern) {
			path := filepath.Join(root, filepath.FromSlash(pattern))
			read(root, path, env)
			continue
		}
		for path := range overlays {
			if !pathWithinDirectory(path, root) {
				continue
			}
			rel, err := filepath.Rel(root, path)
			if err == nil && fiveMAssetMatchGlob(pattern, filepath.ToSlash(rel)) {
				read(root, path, env)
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
			if d.IsDir() {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err == nil && fiveMAssetMatchGlob(pattern, filepath.ToSlash(rel)) {
				read(root, path, env)
			}
			return nil
		})
	}
}

// graphSourceTree computes positions for source files that are not Lua documents.
func graphSourceTree(source, encoding string) *ast.Tree {
	tree := &ast.Tree{Source: []byte(source), LineOffsets: []uint32{0}}
	for i := 0; i < len(source); i++ {
		if source[i] == '\n' {
			tree.LineOffsets = append(tree.LineOffsets, uint32(i+1))
		}
	}
	tree.SetPositionEncoding(encoding)
	return tree
}

// graphReadSource accepts only regular resource files or unsaved new files in
// existing directories; it never follows a symlink out of the resource.
func (s *Server) graphReadSource(root, path string, overlays map[string]string) (string, bool) {
	if !pathWithinDirectory(path, root) || s.isIgnored(path, filepath.Base(path)) {
		return "", false
	}
	for dir := filepath.Dir(path); dir != root && pathWithinDirectory(dir, root); dir = filepath.Dir(dir) {
		if s.isIgnored(dir, filepath.Base(dir)) {
			return "", false
		}
	}
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return "", false
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || real != path {
			return "", false
		}
	} else {
		if !os.IsNotExist(err) {
			return "", false
		}
		if _, ok := overlays[path]; !ok {
			return "", false
		}
		dir := filepath.Dir(path)
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || real != dir {
			return "", false
		}
	}
	if source, ok := overlays[path]; ok {
		return source, s.MaxFileSize <= 0 || int64(len(source)) <= s.MaxFileSize
	}
	if s.MaxFileSize > 0 && info.Size() > s.MaxFileSize {
		return "", false
	}
	data, err := os.ReadFile(path)
	return string(data), err == nil
}
