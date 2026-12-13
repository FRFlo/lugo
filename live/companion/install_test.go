package companion

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/localization"
)

func installEnv(t *testing.T) (*live.Env, string) {
	env := newEnv(t, "http://127.0.0.1:1")
	root := env.Workspace.Root()
	if err := Register(env); err != nil {
		t.Fatal(err)
	}
	return env, root
}

func TestInstall(t *testing.T) {
	env, root := installEnv(t)
	out := mustCall(t, env, "companion.install", map[string]any{"dir": "resources/[local]"})
	target := filepath.Join(root, "resources", "[local]", "lugo_companion")
	for _, name := range []string{"fxmanifest.lua", "shared/core.lua", "server/core.lua", "client/core.lua", "trace.lua", ".lugo_companion"} {
		if _, err := os.Stat(filepath.Join(target, name)); err != nil {
			t.Fatalf("%s missing: %v", name, err)
		}
	}
	if len(out["created"].([]any)) == 0 || len(out["outdated"].([]any)) != 0 {
		t.Fatalf("%v", out)
	}
	cfg := strings.Join(toStrings(out["serverCfg"]), "\n")
	for _, want := range []string{`set lugo_token "<value of the environment variable LUGO_TEST_TOKEN`, `set lugo_clients "license:abc"`, "add_ace resource.lugo_companion command allow", "ensure lugo_companion"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("serverCfg lacks %q:\n%s", want, cfg)
		}
	}
	if strings.Contains(cfg, testToken) {
		t.Fatal("the secret is revealed")
	}
	// A second run changes nothing; a modified file is reported, then updated on request.
	out = mustCall(t, env, "companion.install", map[string]any{"dir": "resources/[local]"})
	if len(out["created"].([]any)) != 0 || len(out["updated"].([]any)) != 0 {
		t.Fatalf("%v", out)
	}
	core := filepath.Join(target, "server", "core.lua")
	if err := os.WriteFile(core, []byte("-- edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "server", "mine.lua"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out = mustCall(t, env, "companion.install", map[string]any{"dir": "resources/[local]"})
	if got := toStrings(out["outdated"]); len(got) != 1 || got[0] != "server/core.lua" {
		t.Fatalf("%v", out)
	}
	if got := toStrings(out["extra"]); len(got) != 1 || got[0] != "server/mine.lua" {
		t.Fatalf("%v", out)
	}
	if data, _ := os.ReadFile(core); string(data) != "-- edited" {
		t.Fatal("an outdated file was overwritten without asking")
	}
	mustCall(t, env, "companion.install", map[string]any{"dir": "resources/[local]", "overwrite": true})
	if data, _ := os.ReadFile(core); string(data) == "-- edited" {
		t.Fatal("overwrite did not update")
	}
	if _, err := os.Stat(filepath.Join(target, "server", "mine.lua")); err != nil {
		t.Fatal("a foreign file was removed")
	}
}

func TestInstallRefusals(t *testing.T) {
	env, root := installEnv(t)
	_, err := call(t, env, "companion.install", map[string]any{"dir": "../outside"})
	wantCode(t, err, live.CodeInvalid)
	_, err = call(t, env, "companion.install", map[string]any{"dir": "/etc"})
	wantCode(t, err, live.CodeInvalid)

	foreign := filepath.Join(root, "res", "lugo_companion")
	if err := os.MkdirAll(foreign, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(foreign, "fxmanifest.lua"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = call(t, env, "companion.install", map[string]any{"dir": "res"})
	wantCode(t, err, live.CodeNotAllowed)
	if data, _ := os.ReadFile(filepath.Join(foreign, "fxmanifest.lua")); string(data) != "mine" {
		t.Fatal("a foreign directory was modified")
	}

	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip("symlinks unavailable")
	}
	_, err = call(t, env, "companion.install", map[string]any{"dir": "link"})
	wantCode(t, err, live.CodeNotAllowed)
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatal("wrote through a symlink")
	}

	// A symlinked file inside a managed directory is refused too.
	managed := filepath.Join(root, "ok")
	mustCall(t, env, "companion.install", map[string]any{"dir": "ok"})
	secret := filepath.Join(outside, "secret")
	_ = os.WriteFile(secret, []byte("secret"), 0o600)
	trace := filepath.Join(managed, "lugo_companion", "trace.lua")
	_ = os.Remove(trace)
	if err := os.Symlink(secret, trace); err != nil {
		t.Skip("symlinks unavailable")
	}
	_, err = call(t, env, "companion.install", map[string]any{"dir": "ok", "overwrite": true})
	wantCode(t, err, live.CodeNotAllowed)
	if data, _ := os.ReadFile(secret); string(data) != "secret" {
		t.Fatal("wrote through a file symlink")
	}
}

func TestRegisteredActionsAreDescribed(t *testing.T) {
	env, _ := installEnv(t)
	names := []string{}
	for _, action := range env.Registry.Actions() {
		names = append(names, action.Name)
		for _, locale := range []string{"en", "fr"} {
			key := "live.action." + action.Name
			if text := localization.Message(locale, key); text == "" || text == key {
				t.Errorf("%s has no %s description", action.Name, locale)
			}
		}
	}
	if len(names) != 13 {
		t.Fatalf("actions: %v", names)
	}
}

func toStrings(value any) []string {
	var out []string
	for _, item := range value.([]any) {
		out = append(out, item.(string))
	}
	return out
}
