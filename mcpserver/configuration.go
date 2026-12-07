package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/lsp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type configureArgs struct {
	Options json.RawMessage `json:"options"`
}

// NewWorkspaceWithInitialOptions builds an MCP workspace from the VS Code
// startup payload. Integrations should call this instead of NewMCPWorkspace
// when LUGO_MCP_OPTIONS is present so settings are active before indexing.
func NewWorkspaceWithInitialOptions(root, raw string) (*lsp.Server, error) {
	var options lsp.InitializationOptions
	if raw == "" {
		raw = "{}"
	}
	{
		decoder := json.NewDecoder(bytes.NewBufferString(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&options); err != nil {
			return nil, fmt.Errorf(message("mcp.config.options-env"), localizeJSONDecodeError(err, []byte(raw)))
		}
		rootAbs, err := filepath.Abs(root)
		if err != nil {
			return nil, err
		}
		rootReal, err := filepath.EvalSymlinks(rootAbs)
		if err != nil {
			return nil, fmt.Errorf(message("lsp-mcp.resolve-root"), err)
		}
		for i, configured := range options.LibraryPaths {
			candidate, err := configuredLibraryDirectory(rootReal, configured)
			if err != nil {
				return nil, fmt.Errorf(message("mcp.config.library-index"), i, err)
			}
			options.LibraryPaths[i] = candidate
		}
	}
	workspace, err := lsp.NewMCPWorkspaceWithOptions(root, options)
	if err != nil {
		return nil, err
	}
	// This list is supplied by the host integration. It is deliberately
	// separate from Lugo's options and never populated by scanning siblings.
	var declaredFolders []string
	if rawFolders := os.Getenv("LUGO_MCP_WORKSPACE_FOLDERS"); rawFolders != "" {
		decoder := json.NewDecoder(strings.NewReader(rawFolders))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&declaredFolders); err != nil {
			return nil, fmt.Errorf(message("mcp.config.folders-env"), localizeJSONDecodeError(err, []byte(rawFolders)))
		}
		if declaredFolders == nil {
			return nil, fmt.Errorf("%s", message("mcp.config.folders-array"))
		}
		if err := workspace.MCPSetWorkspaceFolders(declaredFolders); err != nil {
			return nil, fmt.Errorf(message("mcp.config.folders"), err)
		}
	}
	return workspace, nil
}

// registerConfigurationTools registers workspace configuration without
// coupling it to MCP server construction. The caller can add it when wiring
// the MCP server into the process.
func (s *server) registerConfigurationTools(m *mcp.Server) {
	var mu sync.Mutex
	initial, err := json.Marshal(s.workspace.MCPConfiguration())
	if err != nil {
		initial = []byte(`{}`)
	}
	var overrides map[string]json.RawMessage
	_ = json.Unmarshal(initial, &overrides)
	s.tool(m, &mcp.Tool{
		Name:         "lugo_configure",
		Description:  s.message("mcp.description.lugo_configure"),
		InputSchema:  schema(`{"type":"object","required":["options"],"properties":{"options":{"type":"object"}}}`),
		OutputSchema: schema(`{"type":"object","required":["configured"],"properties":{"configured":{"type":"boolean"}}}`),
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args configureArgs
		if req == nil || req.Params == nil || len(req.Params.Arguments) == 0 {
			return nil, fmt.Errorf("%s", s.message("mcp.config.required"))
		}
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return nil, err
		}
		if len(args.Options) == 0 || bytes.Equal(args.Options, []byte("null")) {
			return nil, fmt.Errorf("%s", s.message("mcp.config.object"))
		}
		var update map[string]json.RawMessage
		if err := json.Unmarshal(args.Options, &update); err != nil || update == nil {
			if err == nil {
				err = fmt.Errorf("%s", s.message("mcp.config.object"))
			}
			return nil, err
		}

		mu.Lock()
		defer mu.Unlock()
		next := make(map[string]json.RawMessage, len(overrides)+len(update))
		for key, value := range overrides {
			next[key] = append(json.RawMessage(nil), value...)
		}
		for key, value := range update {
			next[key] = append(json.RawMessage(nil), value...)
		}
		if raw, ok := update["libraryPaths"]; ok {
			var paths []string
			if err := json.Unmarshal(raw, &paths); err != nil {
				return nil, fmt.Errorf(s.message("mcp.config.libraries"), localizeJSONDecodeError(err, raw))
			}
			for i, path := range paths {
				resolved, err := configuredLibraryDirectory(s.root, path)
				if err != nil {
					return nil, fmt.Errorf(s.message("mcp.config.library-index"), i, err)
				}
				paths[i] = resolved
			}
			next["libraryPaths"], _ = json.Marshal(paths)
		}
		merged, err := json.Marshal(next)
		if err != nil {
			return nil, err
		}
		var options lsp.InitializationOptions
		decoder := json.NewDecoder(bytes.NewReader(merged))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&options); err != nil {
			return nil, fmt.Errorf(s.message("mcp.config.invalid"), localizeJSONDecodeError(err, merged))
		}
		if telemetryOptedOut() {
			options.TelemetryEnabled = false
		}

		s.workspaceMu.Lock()
		s.workspace.MCPApplyConfiguration(options)
		s.workspaceMu.Unlock()
		overrides = next
		return structuredResult(`{"configured":true}`), nil
	})
}

// configuredLibraryDirectory resolves one explicitly granted library root.
// This grant is used for indexing and navigation only; file write paths still
// go through safePath/destinationPath and remain workspace-confined.
func configuredLibraryDirectory(root, configured string) (string, error) {
	if strings.TrimSpace(configured) == "" {
		return "", fmt.Errorf("%s", message("mcp.config.path-empty"))
	}
	path := configured
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf(message("mcp.config.path-resolve"), err)
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s", message("mcp.config.path-directory"))
	}
	return path, nil
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
