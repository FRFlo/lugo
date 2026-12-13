// Package companiontest runs the Lua of the lugo_companion resource under a real
// Lua 5.4 with a small fake FiveM runtime (testdata/fivem_mock.lua). It lets
// every feature test its own Lua methods without a game or a server.
//
// It locates the sources through the path of this file, so it works from a
// checkout, which is where tests run.
package companiontest

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// FindLua returns a Lua 5.4 interpreter: $LUGO_LUA, lua5.4, lua54 or lua.
func FindLua() (string, bool) {
	candidates := []string{"lua5.4", "lua54", "lua"}
	if custom := os.Getenv("LUGO_LUA"); custom != "" {
		candidates = []string{custom}
	}
	for _, name := range candidates {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if out, err := exec.Command(path, "-v").CombinedOutput(); err == nil && strings.Contains(string(out), "Lua 5.4") {
			return path, true
		}
	}
	return "", false
}

func dirs() (resource, testdata string) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Dir(filepath.Dir(file))
	return filepath.Join(root, "resource"), filepath.Join(root, "testdata")
}

// prelude defines what scripts expect: RESOURCE_DIR (the real companion), TESTDATA_DIR,
// TMP_DIR (private to the test, for fake resources) and Mock.
func prelude(tmp string) string {
	resource, testdata := dirs()
	return fmt.Sprintf("RESOURCE_DIR = %q\nTESTDATA_DIR = %q\nTMP_DIR = %q\nMock = dofile(TESTDATA_DIR .. '/fivem_mock.lua')\n", resource, testdata, tmp)
}

// RunLua runs script with Mock, RESOURCE_DIR, TESTDATA_DIR and TMP_DIR defined and
// returns what it printed. A Lua error fails the test. The test is skipped
// when no Lua 5.4 is found.
func RunLua(t *testing.T, script string) string {
	t.Helper()
	lua, ok := FindLua()
	if !ok {
		t.Skip("no Lua 5.4 interpreter found (set LUGO_LUA)")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "script.lua")
	main := filepath.Join(dir, "main.lua")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, []byte(prelude(dir)+fmt.Sprintf("dofile(%q)\n", path)), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, lua, main)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("lua failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	return stdout.String()
}
