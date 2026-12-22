package setup

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/localization"
)

func message(key string) string { return localization.Message("en", key) }

// home isolates the configuration and returns its path.
func home(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".lugo", "live.json")
	t.Setenv(live.ConfigEnv, path)
	return path
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEditServerCfg(t *testing.T) {
	cfg := []byte("sv_hostname \"x\"\r\n  ensure mapmanager\r\nensure garage")
	first := editServerCfg(cfg, []string{"set a 1"})
	want := "sv_hostname \"x\"\r\n  ensure mapmanager\r\nensure garage\r\n\r\n" + blockStart + "\r\nset a 1\r\n" + blockEnd + "\r\n"
	if string(first) != want {
		t.Fatalf("got %q\nwant %q", first, want)
	}
	if again := editServerCfg(first, []string{"set a 1"}); string(again) != want {
		t.Fatalf("not idempotent: %q", again)
	}
	if changed := editServerCfg(first, []string{"set a 2"}); string(changed) != strings.Replace(want, "a 1", "a 2", 1) {
		t.Fatalf("update: %q", changed)
	}
	if got := editServerCfg([]byte("exec more.cfg"), []string{"x"}); !strings.HasPrefix(string(got), "exec more.cfg\n\n"+blockStart) {
		t.Fatalf("append: %q", got)
	}
	// A block written before the first ensure by an older version moves to the end.
	old := "sv_hostname x\n" + blockStart + "\nset a 1\n" + blockEnd + "\n\nensure garage\n"
	if got, want := string(editServerCfg([]byte(old), []string{"set a 1"})), "sv_hostname x\nensure garage\n\n"+blockStart+"\nset a 1\n"+blockEnd+"\n"; got != want {
		t.Fatalf("move: got %q\nwant %q", got, want)
	}
	for _, damaged := range []string{blockStart + "\n", blockEnd + "\n" + blockStart, string(first) + "\n" + string(first)} {
		if editServerCfg([]byte(damaged), nil) != nil {
			t.Errorf("damaged markers accepted: %q", damaged)
		}
	}
}

func TestPrepareRefuses(t *testing.T) {
	home(t)
	root := t.TempDir()
	write(t, filepath.Join(root, "notes.txt"), "x")
	base := Args{Development: true, Provider: "none", Address: "127.0.0.1:30120"}
	for name, tc := range map[string]struct {
		edit func(*Args)
		want string
	}{
		"not confirmed":      {func(a *Args) { a.Development = false }, "development server"},
		"no address":         {func(a *Args) { a.Address = "" }, "address"},
		"other file":         {func(a *Args) { a.ServerCfg = "notes.txt" }, ".cfg"},
		"console injection":  {func(a *Args) { a.Clients = []ClientArgs{{"me", "license:1\";quit;\""}} }, "identifier"},
		"clear text remote":  {func(a *Args) { a.CompanionURL = "http://203.0.113.4:30120/lugo_companion" }, "https"},
		"clear text panel":   {func(a *Args) { a.Provider, a.PanelURL, a.PanelServerID = "pterodactyl", "http://panel.test", "1" }, "https"},
		"relative program":   {func(a *Args) { a.Provider, a.Command = "process", "FXServer.exe" }, "absolute"},
		"missing server.cfg": {func(a *Args) { a.ServerCfg = "server.cfg" }, "does not exist"},
	} {
		args := base
		tc.edit(&args)
		if _, err := Prepare(args, root); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	t.Setenv(live.ConfigEnv, live.ConfigOff)
	if _, err := Prepare(base, root); live.AsError(err).Code != live.CodeNotAllowed {
		t.Errorf("setup works although live control is off: %v", err)
	}
}

func TestLocalInstallation(t *testing.T) {
	configPath := home(t)
	data := t.TempDir()
	root := filepath.Join(data, "resources", "[local]")
	cfgPath := filepath.Join(data, "server.cfg")
	write(t, filepath.Join(root, "garage", "fxmanifest.lua"), "")
	write(t, cfgPath, "endpoint_add_tcp \"0.0.0.0:30121\"\nensure garage\n")

	report := Detect(t.Context(), root)
	if len(report.ServerCfgs) != 1 || report.ServerCfgs[0].Address != "127.0.0.1:30121" || report.ServerCfgs[0].Resources != filepath.Join(data, "resources") {
		t.Fatalf("detected %+v", report.ServerCfgs)
	}

	args := Args{Development: true, Provider: "none", Address: "127.0.0.1:30121", ServerCfg: cfgPath, Clients: []ClientArgs{{"me", "license:abc"}}}
	plan, err := Prepare(args, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(configPath); err == nil {
		t.Fatal("preparing wrote something")
	}
	result, err := plan.Execute(t.Context())
	if err != nil || len(result.Changed) != 3 || result.ManualFile != "" {
		t.Fatalf("%+v %v", result, err)
	}
	token := strings.TrimSpace(read(t, filepath.Join(filepath.Dir(configPath), "companion.token")))
	cfg := read(t, cfgPath)
	if len(token) != 64 || !strings.Contains(cfg, `set lugo_token "`+token+`"`) || !strings.Contains(cfg, `set lugo_clients "license:abc"`) || strings.Index(cfg, "ensure lugo_companion") < strings.Index(cfg, "ensure garage") {
		t.Fatalf("server.cfg:\n%s", cfg)
	}
	if encoded, _ := json.Marshal(result); strings.Contains(string(encoded), token) {
		t.Fatal("the agent sees the token")
	}
	if backup := read(t, cfgPath+backupSuffix); strings.Contains(backup, "lugo") {
		t.Fatalf("backup: %s", backup)
	}
	if _, err := os.Stat(filepath.Join(data, "resources", category, "lugo_companion", "fxmanifest.lua")); err != nil {
		t.Fatal(err)
	}
	config, err := live.LoadConfig()
	if err != nil || !config.Covers(filepath.Join(root, "garage")) || config.Covers(t.TempDir()) {
		t.Fatalf("%+v %v", config, err)
	}

	// Another project later adds itself and keeps everything else.
	other := t.TempDir()
	plan, err = Prepare(Args{Development: true, Clients: []ClientArgs{{"second", "license:def"}}, ServerCfg: cfgPath}, other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	config, _ = live.LoadConfig()
	if len(config.Clients) != 2 || len(config.Workspaces) != 2 || config.Server.Address != "127.0.0.1:30121" {
		t.Fatalf("%+v", config)
	}
	cfg = read(t, cfgPath)
	if strings.Count(cfg, blockStart) != 1 || !strings.Contains(cfg, token) || !strings.Contains(cfg, `"license:abc,license:def"`) {
		t.Fatalf("server.cfg:\n%s", cfg)
	}
}

func TestManualLinesStayInAPrivateFile(t *testing.T) {
	configPath := home(t)
	plan, err := Prepare(Args{Development: true, Provider: "none", Address: "203.0.113.4:30120"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := plan.Execute(t.Context())
	if err != nil || outcome.ManualFile != filepath.Join(filepath.Dir(configPath), "server.cfg.lugo") {
		t.Fatalf("%+v %v", outcome, err)
	}
	if lines := read(t, outcome.ManualFile); !strings.Contains(lines, "set lugo_token") {
		t.Fatalf("the user gets no lines: %s", lines)
	}
	if info, err := os.Stat(outcome.ManualFile); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("the lines are readable by others: %v", err)
	}
	encoded, _ := json.Marshal(outcome)
	if strings.Contains(string(encoded), "set lugo_token") {
		t.Fatalf("the agent sees the token: %s", encoded)
	}
	if next := strings.Join(outcome.Next, "\n"); !strings.Contains(next, outcome.ManualFile) || !strings.Contains(next, "web_baseUrl") || !strings.Contains(next, "lugo_players") {
		t.Fatalf("next: %s", next)
	}
}

// fakePanel keeps files in memory and answers like the client API.
type fakePanel struct {
	mu    sync.Mutex
	key   string
	files map[string]string
}

func (p *fakePanel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+p.key {
		http.Error(w, `{"errors":[{"detail":"bad key"}]}`, http.StatusUnauthorized)
		return
	}
	switch strings.TrimPrefix(r.URL.Path, "/api/client/servers/ab12/files/") {
	case "list":
		dir := r.URL.Query().Get("directory")
		names := map[string]bool{}
		for name := range p.files {
			if rest, ok := strings.CutPrefix(name, strings.TrimSuffix(dir, "/")+"/"); ok {
				first, _, nested := strings.Cut(rest, "/")
				names[first] = !nested
			}
		}
		if len(names) == 0 {
			http.Error(w, `{}`, http.StatusNotFound)
			return
		}
		data := []any{}
		for name, isFile := range names {
			data = append(data, map[string]any{"attributes": map[string]any{"name": name, "is_file": isFile}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	case "contents":
		content, ok := p.files[r.URL.Query().Get("file")]
		if !ok {
			http.Error(w, `{}`, http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, content)
	case "write":
		body, _ := io.ReadAll(r.Body)
		p.files[r.URL.Query().Get("file")] = string(body)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func TestPanelInstallation(t *testing.T) {
	configPath := home(t)
	panel := &fakePanel{key: "ptlc_secret", files: map[string]string{
		"/txData/dev.base/server.cfg": "ensure garage\n", "/txData/dev.base/resources/garage/main.lua": "", "/alpine/server.cfg": "decoy",
	}}
	server := httptest.NewServer(panel)
	defer server.Close()
	args := Args{Development: true, Provider: "pterodactyl", Address: "203.0.113.4:30120", PanelURL: server.URL, PanelServerID: "ab12"}
	// The key is not stored yet: the agent learns where the user saves it.
	_, err := Prepare(args, t.TempDir())
	keyFile := filepath.Join(filepath.Dir(configPath), "panel-"+strings.ReplaceAll(strings.TrimPrefix(server.URL, "http://"), ":", "_")+".key")
	if e := live.AsError(err); e == nil || e.Code != live.CodeNotConfigured || !strings.Contains(e.Hint, keyFile) {
		t.Fatalf("missing key: %v", err)
	}
	if _, err := os.Stat(configPath); err == nil {
		t.Fatal("a missing key left a configuration")
	}
	write(t, keyFile, "wrong\n")
	plan, err := Prepare(args, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Execute(t.Context()); live.AsError(err).Code != live.CodeNotAllowed {
		t.Fatalf("a refused key must let the user retry: %v", err)
	}
	if _, err := os.Stat(configPath); err == nil {
		t.Fatal("a failed installation left a configuration")
	}
	write(t, keyFile, "ptlc_secret\n")
	outcome, err := plan.Execute(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if encoded, _ := json.Marshal(outcome); strings.Contains(string(encoded), "ptlc_secret") {
		t.Fatal("the outcome repeats the key")
	}
	cfg := panel.files["/txData/dev.base/server.cfg"]
	if !strings.Contains(cfg, "ensure lugo_companion") || panel.files["/txData/dev.base/server.cfg"+backupSuffix] != "ensure garage\n" || panel.files["/alpine/server.cfg"] != "decoy" {
		t.Fatalf("%s", cfg)
	}
	target := path.Join("/txData/dev.base/resources", category, "lugo_companion")
	if panel.files[target+"/fxmanifest.lua"] == "" || panel.files[target+"/.lugo_companion"] == "" {
		t.Fatal("the companion is not complete")
	}
	if strings.Contains(read(t, configPath), "ptlc_secret") {
		t.Fatal("the configuration contains the key")
	}

	// The stored key is used again for the same panel only.
	same, err := Prepare(args, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	args.PanelURL = "https://evil.test"
	if _, err := Prepare(args, t.TempDir()); live.AsError(err).Code != live.CodeNotConfigured || !strings.Contains(live.AsError(err).Hint, "panel-evil.test.key") {
		t.Fatalf("the key would be sent to another host: %v", err)
	}

	// A directory that Lugo did not create is left alone.
	delete(panel.files, target+"/.lugo_companion")
	if _, err := same.Execute(t.Context()); live.AsError(err).Code != live.CodeNotAllowed {
		t.Fatalf("%v", err)
	}
	panel.files["/other/server.cfg"] = ""
	if _, err := same.Execute(t.Context()); err == nil || !strings.Contains(err.Error(), "/other/server.cfg") {
		t.Fatalf("an ambiguous server.cfg must be a question: %v", err)
	}
}

// Adding the player once the server runs must keep everything else, the
// companion token included: the running server already uses it.
func TestAddingAClientKeepsTheRest(t *testing.T) {
	configPath := home(t)
	data := t.TempDir()
	program := filepath.Join(data, "FXServer.exe")
	cfgPath := filepath.Join(data, "server.cfg")
	write(t, program, "")
	write(t, cfgPath, "ensure garage\n")
	write(t, filepath.Join(data, "resources", "garage", "fxmanifest.lua"), "")
	first := Args{Development: true, Provider: "process", Address: "127.0.0.1:30130", Command: program, Dir: data, Args: []string{"+exec", "server.cfg"}, ServerCfg: cfgPath, CompanionURL: "http://127.0.0.1:30130/lugo_companion"}
	plan, err := Prepare(first, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Execute(t.Context()); err != nil {
		t.Fatal(err)
	}
	before, _ := live.LoadConfig()
	token := read(t, filepath.Join(filepath.Dir(configPath), "companion.token"))

	// As an agent does once the player joined: only the client, not where
	// server.cfg is.
	plan, err = Prepare(Args{Development: true, Clients: []ClientArgs{{"me", "license:abc"}}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := plan.Execute(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	after := outcome.Config
	if after.Server.Provider != "process" || after.Server.Address != before.Server.Address || after.Server.Process.Command != program ||
		strings.Join(after.Server.Process.Args, " ") != "+exec server.cfg" || after.Companion.URL != before.Companion.URL || len(after.Clients) != 1 {
		t.Fatalf("lost settings: %+v", after)
	}
	if read(t, filepath.Join(filepath.Dir(configPath), "companion.token")) != token || !strings.Contains(read(t, cfgPath), `set lugo_clients "license:abc"`) {
		t.Fatal("the token changed or the client is not in server.cfg")
	}
	if outcome.ManualFile != "" || !slices.Contains(outcome.Changed, cfgPath) {
		t.Fatalf("server.cfg was not edited: %+v", outcome)
	}
}

func TestServerCfgOfALocalProcess(t *testing.T) {
	data := t.TempDir()
	write(t, filepath.Join(data, "server.cfg"), "")
	write(t, filepath.Join(data, "other.cfg"), "")
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"exec":           {[]string{"+set", "x", "1", "+exec", "other.cfg"}, filepath.Join(data, "other.cfg")},
		"absolute exec":  {[]string{"+exec", filepath.Join(data, "other.cfg")}, filepath.Join(data, "other.cfg")},
		"data directory": {nil, filepath.Join(data, "server.cfg")},
		"missing exec":   {[]string{"+exec", "gone.cfg"}, ""},
	} {
		s := live.ServerConfig{Provider: "process", Process: &live.ProcessConfig{Dir: data, Args: tc.args}}
		if got := execedCfg(s); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if got := execedCfg(live.ServerConfig{Provider: "txadmin"}); got != "" {
		t.Errorf("txadmin: %q", got)
	}
}
