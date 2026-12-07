package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type readLibraryDocumentArgs struct {
	Path string `json:"path"`
}

// registerLibraryTools exposes read-only access to explicitly configured
// external library source files. These roots do not extend workspace write
// permissions.
func (s *server) registerLibraryTools(m *mcp.Server) {
	s.tool(m, &mcp.Tool{
		Name:        "lugo_read_library_document",
		Description: s.message("mcp.description.lugo_read_library_document"),
		InputSchema: schema(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"}}}`),
	}, s.readLibraryDocument)
}

func (s *server) readLibraryDocument(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if req == nil || req.Params == nil {
		return nil, fmt.Errorf("%s", s.message("mcp.library.path_required"))
	}
	var args readLibraryDocumentArgs
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(args.Path) || strings.TrimSpace(args.Path) == "" {
		return nil, fmt.Errorf("%s", s.message("mcp.library.absolute_path"))
	}

	resolved, err := filepath.EvalSymlinks(args.Path)
	if err != nil {
		return nil, fmt.Errorf("%s", s.message("mcp.library.unavailable"))
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return nil, fmt.Errorf("%s", s.message("mcp.library.unavailable"))
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s", s.message("mcp.library.unavailable"))
	}

	// LibraryPaths can change through lugo_configure. Take the same lock used
	// while applying configuration, so each authorization check sees one
	// complete configuration snapshot.
	s.workspaceMu.RLock()
	allowed := false
	for _, root := range s.workspace.LibraryPaths {
		root, rootErr := filepath.EvalSymlinks(root)
		if rootErr != nil {
			continue
		}
		root, rootErr = filepath.Abs(root)
		if rootErr != nil {
			continue
		}
		rel, relErr := filepath.Rel(root, resolved)
		if relErr == nil && rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			allowed = true
			break
		}
	}
	s.workspaceMu.RUnlock()
	if !allowed {
		return nil, fmt.Errorf("%s", s.message("mcp.library.outside"))
	}

	file, err := os.Open(resolved)
	if err != nil {
		return nil, fmt.Errorf("%s", s.message("mcp.library.unavailable"))
	}
	defer file.Close()

	limit := s.workspace.MaxFileSize
	if limit <= 0 {
		limit = 16 << 20
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, fmt.Errorf(s.message("mcp.library.read"), err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s", s.message("mcp.library.too_large"))
	}
	return textResult(string(data)), nil
}
