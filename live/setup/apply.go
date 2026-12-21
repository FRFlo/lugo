package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/companion"
	"github.com/FRFlo/lugo/live/server"
)

const (
	category     = "[lugo]" // FXServer looks for resources inside [directories]
	backupSuffix = ".lugo-backup"
)

// Outcome is what the agent learns. It never contains a credential.
type Outcome struct {
	Changed []string `json:"changed"`
	Next    []string `json:"next"`
	// Manual holds the lines the user must paste, for the page only: they
	// contain the companion token.
	Manual []string     `json:"-"`
	Config *live.Config `json:"-"`
}

// Execute applies an approved plan. It can run again after a failure: every
// step is idempotent, and the configuration is written last.
func (p *Plan) Execute(ctx context.Context, secrets map[string]string) (*Outcome, error) {
	for _, field := range p.Secrets {
		value := strings.TrimSpace(secrets[field.ID])
		if value == "" {
			if !field.Known {
				return nil, live.Errorf(live.CodeInvalid, "a password or key is missing")
			}
			continue
		}
		if err := writePrivate(field.file, []byte(value+"\n")); err != nil {
			return nil, err
		}
	}
	token, err := p.companionToken()
	if err != nil {
		return nil, err
	}
	out := &Outcome{Changed: []string{}}
	lines := companion.ServerCfg(token, p.clients)
	if p.panel {
		err = p.applyPanel(ctx, lines, out)
	} else {
		err = p.applyLocal(lines, out)
	}
	if err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(p.config, "", "  ")
	if err != nil {
		return nil, err
	}
	if previous, err := os.ReadFile(p.configPath); err == nil {
		if err := writePrivate(p.configPath+".bak", previous); err != nil {
			return nil, err
		}
	}
	if err := writePrivate(p.configPath, data); err != nil {
		return nil, err
	}
	out.Changed = append(out.Changed, p.configPath)
	if out.Config, err = live.ParseConfig(data); err != nil {
		return nil, err
	}
	out.Next = p.next(out)
	return out, nil
}

func (p *Plan) applyLocal(lines []string, out *Outcome) error {
	if p.resources != "" {
		root, rel := p.resources, category
		if found := findCompanion(root); found != "" {
			rel, _ = filepath.Rel(root, found)
		}
		result, err := companion.Install(root, rel, true)
		if err != nil {
			return err
		}
		if len(result.Created)+len(result.Updated) > 0 {
			out.Changed = append(out.Changed, result.Path)
		}
	}
	if p.serverCfg == "" {
		out.Manual = lines
		return nil
	}
	info, err := os.Stat(p.serverCfg)
	if err != nil {
		return err
	}
	cfg, err := os.ReadFile(p.serverCfg)
	if err != nil {
		return err
	}
	edited := editServerCfg(cfg, lines)
	if edited == nil {
		return errDamaged(p.serverCfg)
	}
	if bytes.Equal(edited, cfg) {
		return nil
	}
	if _, err := os.Lstat(p.serverCfg + backupSuffix); errors.Is(err, fs.ErrNotExist) {
		if err := replaceFile(p.serverCfg+backupSuffix, cfg, info.Mode().Perm()); err != nil {
			return err
		}
	}
	if err := replaceFile(p.serverCfg, edited, info.Mode().Perm()); err != nil {
		return err
	}
	out.Changed = append(out.Changed, p.serverCfg)
	return nil
}

func errDamaged(path string) error {
	return live.Errorf(live.CodeFailed, "the block managed by Lugo in %s is damaged: remove the lines between the two Lugo markers", path)
}

func panelResources(serverCfg, resources string) string {
	if resources == "" {
		resources = path.Join(path.Dir(serverCfg), "resources")
	}
	return path.Join("/", resources)
}

func (p *Plan) applyPanel(ctx context.Context, lines []string, out *Outcome) error {
	panel := server.NewPanelFiles(p.config.Server.Pterodactyl)
	serverCfg := p.serverCfg
	if serverCfg == "" {
		found, err := findPanelCfg(ctx, panel)
		if err != nil {
			return err
		}
		serverCfg = found
	}
	serverCfg = path.Join("/", serverCfg)
	// Read everything first: a wrong path must not leave half an installation.
	cfg, err := panel.Read(ctx, serverCfg)
	if err != nil {
		return err
	}
	edited := editServerCfg(cfg, lines)
	if edited == nil {
		return errDamaged(serverCfg)
	}
	resources := panelResources(serverCfg, p.resources)
	entries, err := panel.List(ctx, resources)
	if err != nil {
		return err
	}
	target := path.Join(resources, category, companion.ResourceName)
	if hasEntry(entries, companion.ResourceName) {
		target = path.Join(resources, companion.ResourceName)
	}
	if err := installOnPanel(ctx, panel, target); err != nil {
		return err
	}
	out.Changed = append(out.Changed, target)
	if bytes.Equal(edited, cfg) {
		return nil
	}
	siblings, err := panel.List(ctx, path.Dir(serverCfg))
	if err != nil {
		return err
	}
	if !hasEntry(siblings, path.Base(serverCfg)+backupSuffix) {
		if err := panel.Write(ctx, serverCfg+backupSuffix, cfg); err != nil {
			return err
		}
	}
	if err := panel.Write(ctx, serverCfg, edited); err != nil {
		return err
	}
	out.Changed = append(out.Changed, serverCfg)
	return nil
}

func hasEntry(entries []server.PanelEntry, name string) bool {
	return slices.ContainsFunc(entries, func(e server.PanelEntry) bool { return e.Name == name })
}

func installOnPanel(ctx context.Context, panel *server.PanelFiles, target string) error {
	entries, err := panel.List(ctx, target)
	if err != nil {
		// A panel answers 404 or 500 for a missing directory, depending on its
		// version. The parent tells which it is.
		parent, parentErr := panel.List(ctx, path.Dir(target))
		if parentErr == nil && hasEntry(parent, companion.ResourceName) {
			return err
		}
		if code := live.AsError(err).Code; code != live.CodeNotFound && code != live.CodeUnavailable {
			return err
		}
		entries = nil
	}
	if len(entries) > 0 && !hasEntry(entries, companion.Marker) {
		return live.Errorf(live.CodeNotAllowed, "%s exists and was not installed by Lugo", target).WithHint("Ask the user to rename or remove that directory.")
	}
	files, err := companion.Files()
	if err != nil {
		return err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	// The marker sorts first, so an interrupted installation can be resumed.
	slices.Sort(names)
	for _, name := range names {
		if err := panel.Write(ctx, path.Join(target, name), files[name]); err != nil {
			return err
		}
	}
	return nil
}

// findPanelCfg looks for a single server.cfg, without flooding the panel.
func findPanelCfg(ctx context.Context, panel *server.PanelFiles) (string, error) {
	skip := []string{"alpine", "cache", "node_modules", "resources", "logs", ".git"}
	var found []string
	queue := []string{"/"}
	for lists := 0; len(queue) > 0 && lists < 40; lists++ {
		dir := queue[0]
		queue = queue[1:]
		entries, err := panel.List(ctx, dir)
		if err != nil {
			if dir == "/" || ctx.Err() != nil {
				return "", err
			}
			continue
		}
		for _, entry := range entries {
			full := path.Join(dir, entry.Name)
			switch {
			case entry.IsFile && entry.Name == "server.cfg":
				found = append(found, full)
			case !entry.IsFile && strings.Count(full, "/") <= 3 && !slices.Contains(skip, entry.Name):
				queue = append(queue, full)
			}
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", live.Errorf(live.CodeNotFound, "no server.cfg was found on the panel: call lugo_setup_apply again with serverCfg")
	}
	return "", live.Errorf(live.CodeInvalid, "several server.cfg files exist: %s. Ask the user which one is used, then call lugo_setup_apply again with serverCfg", strings.Join(found, ", "))
}

// next tells the agent how to finish, without asking the user for what the
// server can answer.
func (p *Plan) next(out *Outcome) []string {
	var steps []string
	hasProvider := p.config.Server.Provider != ""
	restart := "Restart the server with lugo_server_restart (or lugo_server_ensure_up when it is stopped): warn the user first, because connected players are disconnected."
	if !hasProvider {
		restart = "Ask the user to restart the server."
	}
	if out.Manual != nil {
		steps = append(steps, "The page showed the user the lines to paste in server.cfg. Wait for their confirmation.")
		if p.resources == "" {
			steps = append(steps, "The companion resource was not copied: call lugo_companion_install with a workspace directory that is synchronized with the server.")
		}
	}
	if out.Manual == nil {
		steps = append(steps, "server.cfg now contains a secret token, as sv_licenseKey is: tell the user not to commit or share it, and do not print it.")
	}
	process := p.config.Server.Provider == "process"
	if process {
		// The new configuration replaces the environment that owned the process.
		restart = "If Lugo had started the server, applying this configuration stopped it: start it with lugo_server_ensure_up, then let the player join again."
	}
	steps = append(steps, restart)
	if out.Config.Companion.URL == "" {
		step := "The companion address is missing. Run the server console command web_baseUrl"
		if hasProvider {
			step += " with lugo_server_command"
		}
		steps = append(steps, step+", then call lugo_setup_apply with companionUrl https://<that address>/lugo_companion. This sends requests through the Cfx.re proxy; tell the user.")
	}
	if len(p.clients) == 0 {
		step := "No player is declared. Join the server with lugo_game_launch when the game runs on this Windows computer, or ask the user to join, then run the server console command lugo_players"
		if hasProvider {
			step += " with lugo_server_command"
		}
		steps = append(steps, step+". Ask the user which one they are, then call lugo_setup_apply with clients, together with companionUrl if it is missing.")
	}
	if !process {
		steps = append(steps, "If the server already ran with the companion, changing clients needs no restart: run set lugo_clients \"<identifiers separated by commas>\" in the server console.")
	}
	return append(steps,
		"Finish with lugo_live_status, fix what does not answer, and tell the user what works and what does not.")
}
