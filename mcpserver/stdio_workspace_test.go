package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPStdioWorkspaceArgument(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	bin := filepath.Join(t.TempDir(), "lugo")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if output, err := exec.CommandContext(ctx, "go", "build", "-o", bin, "..").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	cwd, explicit := t.TempDir(), t.TempDir()
	for _, tc := range []struct {
		name string
		args []string
		root string
	}{
		{"current directory", []string{"--mcp"}, cwd},
		{"explicit path", []string{"--mcp", explicit}, explicit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(ctx, bin, tc.args...)
			cmd.Dir = cwd
			cmd.Env = append(os.Environ(), "LUGO_MCP_TELEMETRY=0")
			client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "lugo_workspace", Arguments: map[string]any{}})
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(result.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			var workspace struct {
				Root string `json:"root"`
			}
			if err := json.Unmarshal(data, &workspace); err != nil {
				t.Fatal(err)
			}
			if workspace.Root != tc.root {
				t.Fatalf("root = %q, want %q", workspace.Root, tc.root)
			}
		})
	}
}
