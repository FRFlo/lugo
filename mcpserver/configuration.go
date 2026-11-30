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
			return nil, fmt.Errorf("invalid LUGO_MCP_OPTIONS: %w", err)
		}
		rootAbs, err := filepath.Abs(root)
		if err != nil {
			return nil, err
		}
		rootReal, err := filepath.EvalSymlinks(rootAbs)
		if err != nil {
			return nil, fmt.Errorf("resolve workspace root: %w", err)
		}
		for i, configured := range options.LibraryPaths {
			candidate, err := configuredLibraryDirectory(rootReal, configured)
			if err != nil {
				return nil, fmt.Errorf("libraryPaths[%d]: %w", i, err)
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
			return nil, fmt.Errorf("invalid LUGO_MCP_WORKSPACE_FOLDERS: %w", err)
		}
		if declaredFolders == nil {
			return nil, fmt.Errorf("invalid LUGO_MCP_WORKSPACE_FOLDERS: expected an array of directory paths")
		}
		if err := workspace.MCPSetWorkspaceFolders(declaredFolders); err != nil {
			return nil, fmt.Errorf("configure declared workspace folders: %w", err)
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
		Description:  "Configure Lugo LSP options for this workspace. Omitted options keep their current values.",
		InputSchema:  schema(`{"type":"object","required":["options"],"properties":{"options":{"type":"object"}}}`),
		OutputSchema: schema(`{"type":"object","required":["configured"],"properties":{"configured":{"type":"boolean"}}}`),
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args configureArgs
		if req == nil || req.Params == nil || len(req.Params.Arguments) == 0 {
			return nil, fmt.Errorf("options are required")
		}
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return nil, err
		}
		if len(args.Options) == 0 || bytes.Equal(args.Options, []byte("null")) {
			return nil, fmt.Errorf("options must be an object")
		}
		var update map[string]json.RawMessage
		if err := json.Unmarshal(args.Options, &update); err != nil || update == nil {
			if err == nil {
				err = fmt.Errorf("options must be an object")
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
				return nil, fmt.Errorf("libraryPaths: %w", err)
			}
			for i, path := range paths {
				resolved, err := configuredLibraryDirectory(s.root, path)
				if err != nil {
					return nil, fmt.Errorf("libraryPaths[%d]: %w", i, err)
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
			return nil, fmt.Errorf("invalid Lugo options: %w", err)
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
		return "", fmt.Errorf("must be a non-empty directory path")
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
		return "", fmt.Errorf("cannot resolve configured directory: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("must be an existing directory")
	}
	return path, nil
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
