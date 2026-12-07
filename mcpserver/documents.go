package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type openDocumentArgs struct {
	Path    string `json:"path"`
	Text    string `json:"text"`
	Version int    `json:"version"`
}

type closeDocumentArgs struct {
	Path string `json:"path"`
}

type documentOverlayState struct {
	versions map[string]int
}

var documentOverlayStates sync.Map // map[*server]*documentOverlayState

func (s *server) overlayState() *documentOverlayState {
	state, _ := documentOverlayStates.LoadOrStore(s, &documentOverlayState{versions: make(map[string]int)})
	return state.(*documentOverlayState)
}

// documentPath allows a missing leaf for an in-memory document while keeping
// every existing parent symlink confined to the workspace. It never creates
// a file or directory.
func (s *server) documentPath(name string) (string, error) {
	if filepath.IsAbs(name) || strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("%s", s.message("mcp.error.path-relative"))
	}
	clean := filepath.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s", s.message("mcp.error.path-escape"))
	}
	root := s.root
	if strings.HasPrefix(name, "@") {
		parts := strings.SplitN(filepath.FromSlash(strings.TrimPrefix(filepath.ToSlash(name), "@")), string(filepath.Separator), 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", fmt.Errorf("%s", s.message("mcp.error.declared-root"))
		}
		candidate, found := s.declaredRootForSelector(parts[0])
		if !found {
			return "", fmt.Errorf("%s", s.message("mcp.error.unknown-root"))
		}
		root, clean = candidate, filepath.Clean(parts[1])
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf(s.message("mcp.error.resolve-root"), err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", err
	}
	target := filepath.Join(root, clean)
	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return "", fmt.Errorf(s.message("mcp.error.document-parent"), err)
	}
	resolvedParent, err = filepath.Abs(resolvedParent)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, resolvedParent)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s", s.message("mcp.error.path-escape"))
	}
	path := filepath.Join(resolvedParent, filepath.Base(target))
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%s", s.message("mcp.error.document-regular"))
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return path, nil
}

func (s *server) documentReference(name string) (uri, key, diskPath string, err error) {
	if strings.HasPrefix(name, "untitled:") {
		parsed, parseErr := url.Parse(name)
		if parseErr != nil || parsed.Scheme != "untitled" || (parsed.Opaque == "" && parsed.Path == "") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || len(name) > 4096 || strings.ContainsAny(name, "\r\n\x00") {
			return "", "", "", fmt.Errorf("%s", s.message("mcp.error.untitled-uri"))
		}
		root, rootErr := filepath.EvalSymlinks(s.root)
		if rootErr != nil {
			return "", "", "", fmt.Errorf(s.message("mcp.error.resolve-root"), rootErr)
		}
		digest := sha256.Sum256([]byte(name))
		key := filepath.Join(root, ".lugo-untitled-"+hex.EncodeToString(digest[:])+".lua")
		return name, filepath.ToSlash(filepath.Clean(key)), "", nil
	}
	path, err := s.documentPath(name)
	if err != nil {
		return "", "", "", err
	}
	return s.workspace.MCPDocumentURI(path), filepath.ToSlash(filepath.Clean(path)), path, nil
}

func isUntitledDocumentURI(name string) bool {
	return strings.HasPrefix(name, "untitled:")
}

// registerDocumentTools adds in-memory document lifecycle tools. The caller
// must invoke it from registerTools after constructing the MCP server.
func (s *server) registerDocumentTools(m *mcp.Server) {
	s.tool(m, &mcp.Tool{
		Name: "lugo_open_document", Description: s.message("mcp.description.lugo_open_document"),
		InputSchema: schema(`{"type":"object","required":["path","text","version"],"properties":{"path":{"type":"string"},"text":{"type":"string"},"version":{"type":"integer","minimum":0}}}`),
	}, s.openDocument)
	s.tool(m, &mcp.Tool{
		Name: "lugo_close_document", Description: s.message("mcp.description.lugo_close_document"),
		InputSchema: schema(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"}}}`),
	}, s.closeDocument)
}

func (s *server) openDocument(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args openDocumentArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	uri, key, _, err := s.documentReference(args.Path)
	if err != nil {
		return nil, err
	}
	if args.Version < 0 {
		return nil, fmt.Errorf("%s", s.message("mcp.error.document-version-negative"))
	}
	if s.workspace.MaxFileSize > 0 && int64(len(args.Text)) > s.workspace.MaxFileSize {
		return nil, fmt.Errorf("%s", s.message("mcp.error.document-size"))
	}
	s.workspaceMu.Lock()
	defer s.workspaceMu.Unlock()
	state := s.overlayState()
	if previous, ok := state.versions[key]; ok && args.Version <= previous {
		return nil, fmt.Errorf(s.message("mcp.error.document-version"), args.Version, previous)
	}
	params, _ := json.Marshal(map[string]any{"textDocument": map[string]any{
		"uri": uri, "languageId": "lua", "version": args.Version, "text": args.Text,
	}})
	if err := s.workspace.MCPNotifyContext(ctx, "textDocument/didOpen", params); err != nil {
		return nil, err
	}
	state.versions[key] = args.Version
	return textResult(s.message("mcp.document.opened")), nil
}

func (s *server) closeDocument(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args closeDocumentArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	uri, key, _, err := s.documentReference(args.Path)
	if err != nil {
		return nil, err
	}
	s.workspaceMu.Lock()
	defer s.workspaceMu.Unlock()
	state := s.overlayState()
	if _, ok := state.versions[key]; !ok {
		return nil, fmt.Errorf(s.message("mcp.error.document-not-open"), args.Path)
	}
	params, _ := json.Marshal(map[string]any{"textDocument": map[string]any{"uri": uri}})
	if err := s.workspace.MCPNotifyContext(ctx, "textDocument/didClose", params); err != nil {
		return nil, err
	}
	// didClose drops the overlay; a refresh reparses disk and rebuilds workspace
	// references and diagnostics from the restored source.
	if _, err := s.request(ctx, "lugo/reindex", json.RawMessage(`{}`)); err != nil {
		return nil, err
	}
	delete(state.versions, key)
	if len(state.versions) == 0 {
		documentOverlayStates.Delete(s)
	}
	return textResult(s.message("mcp.document.closed")), nil
}
