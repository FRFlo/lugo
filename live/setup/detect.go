package setup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/companion"
)

// Report is what can be learned without asking the user. It never contains a
// credential.
type Report struct {
	OS        string `json:"os"`
	Workspace string `json:"workspace"`
	Config    struct {
		Path   string `json:"path"`
		Exists bool   `json:"exists"`
		// Problem says why an existing configuration is not used here.
		Problem  string   `json:"problem,omitempty"`
		Provider string   `json:"provider,omitempty"`
		Address  string   `json:"address,omitempty"`
		Clients  []string `json:"clients,omitempty"`
	} `json:"config"`
	ServerCfgs []ServerCfg `json:"serverCfgs"`
	FXServers  []string    `json:"fxServers"`
	Servers    []Server    `json:"runningServers"`
	// TxAdmin is set when something answers on the default txAdmin port.
	TxAdmin string `json:"txAdmin,omitempty"`
	Game    struct {
		Supported bool   `json:"supported"`
		Path      string `json:"path,omitempty"`
	} `json:"game"`
	Questions []Question `json:"questions"`
	Next      []string   `json:"next"`
}

// ServerCfg is a server.cfg found around the workspace.
type ServerCfg struct {
	Path      string `json:"path"`
	Address   string `json:"address,omitempty"`
	Resources string `json:"resourcesDir,omitempty"`
	// Enabled tells that the guided setup already edited it.
	Enabled bool `json:"companionEnabled"`
}

// Server is a FXServer that answers on this computer.
type Server struct {
	Address string `json:"address"`
	Version string `json:"version,omitempty"`
}

// Question is one decision that only the user can take.
type Question struct {
	Argument string   `json:"argument"`
	Ask      string   `json:"ask"`
	Options  []string `json:"options,omitempty"`
	Default  string   `json:"default,omitempty"`
}

const txAdminURL = "http://127.0.0.1:40120"

// Detect looks around the workspace and on the loopback only.
func Detect(ctx context.Context, root string) Report {
	var r Report
	r.OS, r.Workspace = runtime.GOOS, root
	r.Game.Supported = runtime.GOOS == "windows"
	r.Config.Path, _ = live.ConfigPath()
	if _, err := os.Stat(r.Config.Path); err == nil {
		r.Config.Exists = true
		config, err := live.LoadConfig()
		switch {
		case err != nil:
			r.Config.Problem = err.Error()
		case config != nil:
			r.Config.Provider, r.Config.Address = config.Server.Provider, config.Server.Address
			for _, client := range config.Clients {
				r.Config.Clients = append(r.Config.Clients, client.Name)
			}
			if !config.Covers(root) {
				r.Config.Problem = "live control is configured for other workspaces: lugo_setup_apply adds this one"
			}
		}
	}
	r.ServerCfgs = findServerCfgs(root)
	r.FXServers = findFXServers(root)
	addresses := []string{"127.0.0.1:30120"}
	for _, cfg := range r.ServerCfgs {
		if cfg.Address != "" && !slices.Contains(addresses, cfg.Address) && len(addresses) < 5 {
			addresses = append(addresses, cfg.Address)
		}
	}
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r.Servers = []Server{}
	for _, address := range addresses {
		if version, ok := probeServer(ctx, client, address); ok {
			r.Servers = append(r.Servers, Server{Address: address, Version: version})
		}
	}
	if conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", strings.TrimPrefix(txAdminURL, "http://")); err == nil {
		conn.Close()
		r.TxAdmin = txAdminURL
	}
	if cache := os.Getenv("LOCALAPPDATA"); r.Game.Supported && cache != "" {
		if path := filepath.Join(cache, "FiveM", "FiveM.exe"); isFile(path) {
			r.Game.Path = path
		}
	}
	r.Questions, r.Next = questions(&r)
	return r
}

func questions(r *Report) ([]Question, []string) {
	provider := Question{Argument: "provider", Ask: "How is the development server started and stopped?", Options: []string{"pterodactyl (hosting panel, also Pelican)", "txadmin", "process (Lugo starts FXServer on this computer)", "none"}}
	switch {
	case r.Config.Provider != "":
		provider.Default = r.Config.Provider
	case r.TxAdmin != "":
		provider.Default = "txadmin"
	case len(r.FXServers) > 0 && len(r.ServerCfgs) > 0:
		provider.Default = "process"
	}
	address := Question{Argument: "address", Ask: "Which address does the game connect to?"}
	switch {
	case r.Config.Address != "":
		address.Default = r.Config.Address
	case len(r.Servers) > 0:
		address.Default = r.Servers[0].Address
	case len(r.ServerCfgs) > 0:
		address.Default = r.ServerCfgs[0].Address
	}
	list := []Question{
		{Argument: "development", Ask: "Is this a development server, where an agent may restart everything, run any code and change the database? Stop here if it is a production server."},
		provider, address,
		{Argument: "panelUrl, panelServerId", Ask: "Only for pterodactyl: the address of the server's page in the panel. It ends with /server/<id>, which gives both arguments."},
		{Argument: "txadminUrl, txadminUsername", Ask: "Only for txadmin: its address and the account to use.", Default: r.TxAdmin},
		{Argument: "command, args, dir", Ask: "Only for process: confirm the FXServer executable, its arguments and the server data directory."},
	}
	cfg := Question{Argument: "serverCfg", Ask: "Which server.cfg does the server use? On a panel Lugo searches for it. Without access to it, leave it out: Lugo writes the lines to paste into a private file."}
	for _, found := range r.ServerCfgs {
		cfg.Options = append(cfg.Options, found.Path)
	}
	list = append(list, cfg)
	next := []string{
		"Ask the user only what the report does not answer, one question at a time and in their language, proposing the default. Never guess whether the server is a development one.",
		"Never ask for a password, an API key or a token in the conversation: lugo_setup_apply names the file where the user saves it.",
		"Before calling lugo_setup_apply, tell the user what it will change and that it lets you restart the server, run code on it and change its database. Apply only once they agree.",
		"Call lugo_setup_apply with the answers. The player's identifier can be left out: it is found after the first connection.",
	}
	if r.Config.Exists && r.Config.Problem == "" {
		next = append([]string{"Live control is already configured here. Call lugo_live_status to see what answers, and use lugo_setup_apply only to change something: omitted arguments keep their value."}, next...)
	}
	return list, next
}

func probeServer(ctx context.Context, client *http.Client, address string) (version string, ok bool) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/info.json", nil)
	if err != nil {
		return "", false
	}
	response, err := client.Do(request)
	if err != nil {
		return "", false
	}
	defer response.Body.Close()
	var info struct {
		Server string `json:"server"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&info) != nil || info.Server == "" {
		return "", false
	}
	return info.Server, true
}

// searchDirs are the workspace and its three closest parents: a workspace is
// often the resources directory of a server, or one resource.
func searchDirs(root string) []string {
	dirs := []string{root}
	for range 3 {
		parent := filepath.Dir(dirs[len(dirs)-1])
		if parent == dirs[len(dirs)-1] {
			break
		}
		dirs = append(dirs, parent)
	}
	return dirs
}

// existing expands patterns below the search directories. Directory names may
// contain brackets, so only the last part is a pattern.
func existing(root string, patterns ...string) []string {
	found := []string{}
	for _, dir := range searchDirs(root) {
		for _, pattern := range patterns {
			matches, _ := fs.Glob(os.DirFS(dir), pattern)
			for _, match := range matches {
				path := filepath.Join(dir, filepath.FromSlash(match))
				if isFile(path) && !slices.Contains(found, path) && len(found) < 10 {
					found = append(found, path)
				}
			}
		}
	}
	return found
}

func findServerCfgs(root string) []ServerCfg {
	list := []ServerCfg{}
	for _, path := range existing(root, "server.cfg", "*/server.cfg", "txData/*/server.cfg") {
		cfg := ServerCfg{Path: path}
		if data, err := os.ReadFile(path); err == nil {
			cfg.Address = endpoint(data)
			cfg.Enabled = bytes.Contains(data, []byte(blockStart))
		}
		if dir := filepath.Join(filepath.Dir(path), "resources"); isDir(dir) {
			cfg.Resources = dir
		}
		list = append(list, cfg)
	}
	return list
}

func findFXServers(root string) []string {
	name := "run.sh"
	if runtime.GOOS == "windows" {
		name = "FXServer.exe"
	}
	found := existing(root, name, "*/"+name)
	if runtime.GOOS == "windows" {
		for _, path := range []string{`C:\FXServer\server\FXServer.exe`, `C:\FXServer\FXServer.exe`} {
			if isFile(path) && !slices.Contains(found, path) {
				found = append(found, path)
			}
		}
	}
	return found
}

var endpointPattern = regexp.MustCompile(`^\s*endpoint_add_tcp\s+"?([^"\s]+)"?`)

// endpoint returns the address to reach a local server from its server.cfg.
func endpoint(cfg []byte) string {
	lines := bufio.NewScanner(bytes.NewReader(cfg))
	for lines.Scan() {
		if m := endpointPattern.FindStringSubmatch(lines.Text()); m != nil {
			host, port, err := net.SplitHostPort(m[1])
			if err != nil {
				return ""
			}
			if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
				host = "127.0.0.1"
			}
			return net.JoinHostPort(host, port)
		}
	}
	return ""
}

// findCompanion returns the directory holding an installed companion below
// resources, or "". A second copy would be a duplicate resource.
func findCompanion(resources string) string {
	found := ""
	_ = filepath.WalkDir(resources, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if d.Name() == companion.ResourceName {
			found = filepath.Dir(path)
			return filepath.SkipAll
		}
		// FXServer only looks inside [category] directories.
		if path != resources && !strings.HasPrefix(d.Name(), "[") {
			return filepath.SkipDir
		}
		return nil
	})
	return found
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
