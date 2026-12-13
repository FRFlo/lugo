package setup

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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
	want := "sv_hostname \"x\"\r\n" + blockStart + "\r\nset a 1\r\n" + blockEnd + "\r\n\r\n  ensure mapmanager\r\nensure garage"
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

func open(t *testing.T, plan *Plan) *Approval {
	t.Helper()
	a, err := Open(plan, message, plan.Execute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Decline)
	return a
}

func post(t *testing.T, target string, form url.Values, headers ...string) (int, string) {
	t.Helper()
	request, _ := http.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
		if headers[i] == "Host" {
			request.Host = headers[i+1]
		}
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(body)
}

func approve(extra ...string) url.Values {
	form := url.Values{"choice": {"approve"}, "development": {"yes"}}
	for i := 0; i < len(extra); i += 2 {
		form.Set(extra[i], extra[i+1])
	}
	return form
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
	a := open(t, plan)
	if _, err := os.Stat(configPath); err == nil {
		t.Fatal("something was written before the approval")
	}
	status, page := post(t, a.URL(), approve())
	if status != http.StatusOK || !strings.Contains(page, message("live.setup.page.done")) {
		t.Fatalf("%d %s", status, page)
	}
	result := a.Wait(t.Context())
	if result.State != StateDone || len(result.Outcome.Changed) != 3 {
		t.Fatalf("%+v", result)
	}
	token := strings.TrimSpace(read(t, filepath.Join(filepath.Dir(configPath), "companion.token")))
	cfg := read(t, cfgPath)
	if len(token) != 64 || !strings.Contains(cfg, `set lugo_token "`+token+`"`) || !strings.Contains(cfg, `set lugo_clients "license:abc"`) || strings.Index(cfg, "ensure lugo_companion") > strings.Index(cfg, "ensure garage") {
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
	if _, err := plan.Execute(t.Context(), nil); err != nil {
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

func TestPageProtectsTheDecision(t *testing.T) {
	configPath := home(t)
	plan, err := Prepare(Args{Development: true, Provider: "none", Address: "127.0.0.1:30120"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := open(t, plan)
	if status, _ := post(t, a.URL(), approve(), "Origin", "https://evil.test"); status != http.StatusForbidden {
		t.Errorf("another site can approve: %d", status)
	}
	if status, _ := post(t, a.URL(), approve(), "Host", "evil.test"); status != http.StatusForbidden {
		t.Errorf("a rebound name can approve: %d", status)
	}
	if status, _ := post(t, strings.TrimSuffix(a.URL(), a.URL()[len(a.URL())-4:]), approve()); status != http.StatusNotFound {
		t.Errorf("a guessed address answers: %d", status)
	}
	post(t, a.URL(), url.Values{"choice": {"approve"}}) // without the checkbox
	if _, err := os.Stat(configPath); err == nil {
		t.Fatal("installed without a valid approval")
	}
	post(t, a.URL(), url.Values{"choice": {"decline"}})
	if status := a.Wait(t.Context()); status.State != StateDeclined {
		t.Fatalf("%+v", status)
	}
	if _, err := os.Stat(configPath); err == nil {
		t.Fatal("installed after a refusal")
	}
}

func TestManualLinesStayOnThePage(t *testing.T) {
	home(t)
	plan, err := Prepare(Args{Development: true, Provider: "none", Address: "203.0.113.4:30120"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := open(t, plan)
	_, page := post(t, a.URL(), approve())
	if !strings.Contains(page, "set lugo_token") {
		t.Fatalf("the user gets no lines: %s", page)
	}
	status := a.Wait(t.Context())
	encoded, _ := json.Marshal(status)
	if status.State != StateDone || strings.Contains(string(encoded), "set lugo_token") {
		t.Fatalf("%s", encoded)
	}
	if next := strings.Join(status.Outcome.Next, "\n"); !strings.Contains(next, "web_baseUrl") || !strings.Contains(next, "lugo_players") {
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
	plan, err := Prepare(args, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := open(t, plan)
	_, page := post(t, a.URL(), approve("panelKey", "wrong"))
	if status := a.Wait(t.Context()); status.Error == nil || status.Error.Code != live.CodeNotAllowed || !strings.Contains(page, `role="alert"`) {
		t.Fatalf("a refused key must let the user retry: %+v", status)
	}
	if _, err := os.Stat(configPath); err == nil {
		t.Fatal("a failed installation left a configuration")
	}
	if _, page := post(t, a.URL(), approve("panelKey", "ptlc_secret")); strings.Contains(page, "ptlc_secret") {
		t.Fatal("the page repeats the key")
	}
	status := a.Wait(t.Context())
	if status.State != StateDone {
		t.Fatalf("%+v", status.Error)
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

	// The stored key is offered again for the same panel only.
	same, err := Prepare(args, t.TempDir())
	if err != nil || len(same.Secrets) != 1 || !same.Secrets[0].Known {
		t.Fatalf("%+v %v", same, err)
	}
	args.PanelURL = "https://evil.test"
	moved, err := Prepare(args, t.TempDir())
	if err != nil || moved.Secrets[0].Known {
		t.Fatalf("the key would be sent to another host: %+v %v", moved, err)
	}
	if _, err := moved.Execute(t.Context(), nil); err == nil {
		t.Fatal("executed without a key")
	}

	// A directory that Lugo did not create is left alone.
	delete(panel.files, target+"/.lugo_companion")
	if _, err := same.Execute(t.Context(), nil); live.AsError(err).Code != live.CodeNotAllowed {
		t.Fatalf("%v", err)
	}
	panel.files["/other/server.cfg"] = ""
	if _, err := same.Execute(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "/other/server.cfg") {
		t.Fatalf("an ambiguous server.cfg must be a question: %v", err)
	}
}

func TestWaitReturnsTheCurrentStateInTime(t *testing.T) {
	home(t)
	plan, err := Prepare(Args{Development: true, Provider: "none", Address: "127.0.0.1:30120"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if status := open(t, plan).Wait(ctx); status.State != StateWaiting {
		t.Fatalf("%+v", status)
	}
}

func TestPageTextsExist(t *testing.T) {
	for _, locale := range []string{"en", "fr"} {
		for _, key := range slices.Concat([]string{"secret.panelKey", "secret.txadminPassword"},
			[]string{"line.address", "line.panel", "line.txadmin", "line.process", "line.companion", "line.player", "line.searchCfg", "line.editCfg", "line.manualCfg", "line.install", "line.config", "line.workspace"}) {
			if key = "live.setup.page." + key; localization.Message(locale, key) == key {
				t.Errorf("%s: %s is missing", locale, key)
			}
		}
	}
}
