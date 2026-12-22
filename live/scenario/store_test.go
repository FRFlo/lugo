package scenario

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FRFlo/lugo/live"
)

const tiny = `{"name":"garage","description":"d","resources":["garage"],"steps":[{"do":"test.echo"}]}`

func TestSaveListReadDelete(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	var sc map[string]any
	_ = json.Unmarshal([]byte(tiny), &sc)
	result, err := e.call(t, "scenario.save", map[string]any{"scenario": sc})
	if err != nil {
		t.Fatal(err)
	}
	path := result.(map[string]any)["path"].(string)
	if !strings.HasSuffix(path, filepath.FromSlash(".lugo/scenarios/garage.json")) {
		t.Fatal(path)
	}
	if _, err := e.call(t, "scenario.save", map[string]any{"scenario": sc}); code(err) != live.CodeInvalid || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("never overwrite silently: %v", err)
	}
	sc["description"] = "changed"
	if _, err := e.call(t, "scenario.save", map[string]any{"scenario": sc, "replace": true}); err != nil {
		t.Fatal(err)
	}
	read, err := e.call(t, "scenario.read", map[string]any{"name": "garage"})
	if err != nil || read.(*Scenario).Description != "changed" {
		t.Fatalf("%v %v", read, err)
	}
	listed, _ := e.call(t, "scenario.list", map[string]any{})
	infos := listed.(map[string]any)["scenarios"].([]scenarioInfo)
	if len(infos) != 1 || infos[0].Name != "garage" || infos[0].Steps != 1 {
		t.Fatalf("%+v", infos)
	}
	// A saved scenario runs by name.
	if summary, err := e.call(t, "scenario.run", map[string]any{"name": "garage"}); err != nil || summary.(*Summary).Verdict != Passed {
		t.Fatalf("%v %v", summary, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".tmp-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
	if _, err := e.call(t, "scenario.delete", map[string]any{"name": "garage"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.call(t, "scenario.read", map[string]any{"name": "garage"}); code(err) != live.CodeNotFound {
		t.Fatal(err)
	}
	if _, err := e.call(t, "scenario.delete", map[string]any{"name": "garage"}); code(err) != live.CodeNotFound {
		t.Fatal(err)
	}
}

func TestNamesCannotEscape(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	for _, name := range []string{"../evil", "a/b", `a\b`, ".hidden", "", "x.json", strings.Repeat("a", 65), "a b"} {
		for _, action := range []string{"scenario.read", "scenario.delete"} {
			if _, err := e.call(t, action, map[string]any{"name": name}); code(err) != live.CodeInvalid {
				t.Errorf("%s %q: %v", action, name, err)
			}
		}
		if _, err := e.call(t, "scenario.save", map[string]any{"name": name, "scenario": map[string]any{"steps": []any{map[string]any{"do": "test.echo"}}}}); code(err) != live.CodeInvalid {
			t.Errorf("save %q: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(e.ws.root), "evil.json")); err == nil {
		t.Fatal("escaped")
	}
}

func TestSymlinksNeverRedirectScenarioFiles(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	outside := t.TempDir()
	// The scenario directory itself is a link.
	if err := os.MkdirAll(filepath.Join(e.ws.root, ".lugo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(e.ws.root, ".lugo", "scenarios")); err != nil {
		t.Skip("symlinks are not available")
	}
	save := map[string]any{"name": "x", "scenario": map[string]any{"steps": []any{map[string]any{"do": "test.echo"}}}}
	if _, err := e.call(t, "scenario.save", save); code(err) != live.CodeNotAllowed {
		t.Fatalf("%v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatal("wrote through the link")
	}
	// A file that is a link to something outside.
	os.Remove(filepath.Join(e.ws.root, ".lugo", "scenarios"))
	dir := filepath.Join(e.ws.root, ".lugo", "scenarios")
	_ = os.MkdirAll(dir, 0o755)
	secret := filepath.Join(outside, "secret.json")
	_ = os.WriteFile(secret, []byte(tiny), 0o600)
	_ = os.Symlink(secret, filepath.Join(dir, "linked.json"))
	if _, err := e.call(t, "scenario.read", map[string]any{"name": "linked"}); code(err) != live.CodeNotAllowed {
		t.Fatalf("%v", err)
	}
	save["name"] = "linked"
	if _, err := e.call(t, "scenario.save", map[string]any{"name": "linked", "replace": true, "scenario": save["scenario"]}); code(err) != live.CodeNotAllowed {
		t.Fatalf("%v", err)
	}
	if data, _ := os.ReadFile(secret); string(data) != tiny {
		t.Fatal("overwritten through the link")
	}
}

func TestListToleratesBrokenFiles(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	writeFile(t, e.ws.root, ".lugo/scenarios/broken.json", `{"steps": [`)
	writeFile(t, e.ws.root, ".lugo/scenarios/unknown.json", `{"stepz":[]}`)
	writeFile(t, e.ws.root, ".lugo/scenarios/good.json", tiny)
	writeFile(t, e.ws.root, ".lugo/scenarios/notes.txt", "ignored")
	listed, err := e.call(t, "scenario.list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	infos := listed.(map[string]any)["scenarios"].([]scenarioInfo)
	if len(infos) != 3 || infos[0].Name != "broken" || infos[0].Error == "" || infos[1].Name != "good" || infos[1].Error != "" {
		t.Fatalf("%+v", infos)
	}
	empty := newTestEnv(t)
	listed, err = empty.call(t, "scenario.list", map[string]any{})
	if err != nil || len(listed.(map[string]any)["scenarios"].([]scenarioInfo)) != 0 {
		t.Fatalf("%v %v", listed, err)
	}
}
