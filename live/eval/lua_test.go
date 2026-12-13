package eval

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FRFlo/lugo/live/companion/companiontest"
)

// Each file of testdata/lua runs the real engine and the real companion Lua
// under the fake FiveM runtime and prints PASS at the end.
func TestLua(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "lua", "*.lua"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Lua tests found: %v", err)
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".lua"), func(t *testing.T) {
			script, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if out := companiontest.RunLua(t, string(script)); !strings.Contains(out, "PASS") {
				t.Fatalf("test did not finish:\n%s", out)
			}
		})
	}
}

// The server and the client load the same module: one text, two paths.
func TestModulesAreIdentical(t *testing.T) {
	server, err := os.ReadFile("../companion/resource/server/modules/eval.lua")
	if err != nil {
		t.Fatal(err)
	}
	client, err := os.ReadFile("../companion/resource/client/modules/eval.lua")
	if err != nil {
		t.Fatal(err)
	}
	if string(server) != string(client) {
		t.Fatal("server/modules/eval.lua and client/modules/eval.lua differ")
	}
}
