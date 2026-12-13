package setup

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/companion"
)

// Args are the user's answers, as relayed by the agent. An omitted value keeps
// the one of the existing configuration. There is no field for a credential.
type Args struct {
	Development     bool         `json:"development"`
	Provider        string       `json:"provider"`
	Address         string       `json:"address"`
	PanelURL        string       `json:"panelUrl"`
	PanelServerID   string       `json:"panelServerId"`
	TxAdminURL      string       `json:"txadminUrl"`
	TxAdminUsername string       `json:"txadminUsername"`
	Command         string       `json:"command"`
	Args            []string     `json:"args"`
	Dir             string       `json:"dir"`
	CompanionURL    string       `json:"companionUrl"`
	Clients         []ClientArgs `json:"clients"`
	Tools           []string     `json:"tools"`
	ServerCfg       string       `json:"serverCfg"`
	ResourcesDir    string       `json:"resourcesDir"`
}

type ClientArgs struct {
	Name       string `json:"name"`
	Identifier string `json:"identifier"`
}

// Schema describes Args.
var Schema = json.RawMessage(`{"type":"object","additionalProperties":false,"required":["development"],"properties":{
"development":{"type":"boolean","description":"True only when the user said that this is a development server. Never assume it."},
"provider":{"type":"string","enum":["pterodactyl","txadmin","process","none"],"description":"How the server is started. pterodactyl also covers Pelican."},
"address":{"type":"string","description":"Game address with its port, such as 127.0.0.1:30120."},
"panelUrl":{"type":"string","description":"pterodactyl: panel address, without /server/<id>."},
"panelServerId":{"type":"string","description":"pterodactyl: the <id> of /server/<id>."},
"txadminUrl":{"type":"string","description":"txadmin: address, https or on the loopback."},
"txadminUsername":{"type":"string"},
"command":{"type":"string","description":"process: absolute path of the FXServer executable."},
"args":{"type":"array","items":{"type":"string"},"description":"process: arguments, for example [\"+exec\",\"server.cfg\"]."},
"dir":{"type":"string","description":"process: server data directory."},
"companionUrl":{"type":"string","description":"Only for a remote server: https://<value of the console command web_baseUrl>/lugo_companion, or http on the loopback through a tunnel. Can be added by a later call."},
"clients":{"type":"array","description":"The user's own test players. Can be added by a later call: the server console command lugo_players lists identifiers.","items":{"type":"object","additionalProperties":false,"required":["name","identifier"],"properties":{"name":{"type":"string"},"identifier":{"type":"string","description":"For example license:0123abcd."}}}},
"tools":{"type":"array","items":{"type":"string"},"description":"Only expose these features (player) or actions (server.command), for a client that accepts few tools."},
"serverCfg":{"type":"string","description":"Path of server.cfg, on this computer or inside the panel's file manager. Omit it on a panel to search, or when Lugo cannot reach it."},
"resourcesDir":{"type":"string","description":"The server's resources directory when it is not next to server.cfg."}}}`)

// Plan is what will be done once the user approves it.
type Plan struct {
	configPath string
	config     *live.Config
	clients    []string
	// serverCfg and resources are local paths, or panel paths when panel is set.
	serverCfg, resources string
	panel                bool
	Secrets              []SecretField
}

// SecretField is a credential to ask on the page.
type SecretField struct {
	ID string
	// Known tells that a value is stored, so that the field may stay empty.
	Known bool
	file  string
}

var (
	identifierPattern = regexp.MustCompile(`^[a-z0-9]+:[A-Za-z0-9]+$`)
	tokenPattern      = regexp.MustCompile(`^[!#-:<-~]{32,512}$`) // printable, no space, quote or semicolon
)

func invalid(format string, args ...any) error { return live.Errorf(live.CodeInvalid, format, args...) }

// Prepare validates the answers and returns the plan. It writes nothing.
func Prepare(a Args, root string) (*Plan, error) {
	if !a.Development {
		return nil, live.Errorf(live.CodeNotAllowed, "live control is only for a development server: the user must confirm that this is one")
	}
	path, _ := live.ConfigPath()
	if path == "" {
		return nil, live.Errorf(live.CodeNotAllowed, "live control is turned off by %s=%s, or there is no home directory", live.ConfigEnv, live.ConfigOff)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	var c live.Config
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, live.Errorf(live.CodeFailed, "the existing configuration cannot be read: %v", err)
	default:
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&c); err != nil {
			return nil, live.Errorf(live.CodeFailed, "the existing configuration %s is damaged: %v", path, err).WithHint("Ask the user whether to repair or remove that file.")
		}
	}
	// An existing file without workspaces is active everywhere: keep that.
	if len(data) == 0 || len(c.Workspaces) > 0 && !c.Covers(root) {
		c.Workspaces = append(c.Workspaces, root)
	}
	c.Environment = "development"
	p := &Plan{configPath: path, config: &c}
	if err := p.applyServer(a); err != nil {
		return nil, err
	}
	if len(a.Tools) > 0 {
		c.Tools = a.Tools
	}
	if a.CompanionURL != "" {
		c.Companion.URL = a.CompanionURL
	}
	if c.Companion.Token == (live.Secret{}) {
		c.Companion.Token.File = filepath.Join(filepath.Dir(path), "companion.token")
	}
	for _, client := range a.Clients {
		if i := slices.IndexFunc(c.Clients, func(known live.ClientConfig) bool { return known.Name == client.Name }); i >= 0 {
			c.Clients[i].Identifier = client.Identifier
			continue
		}
		c.Clients = append(c.Clients, live.ClientConfig{Name: client.Name, Identifier: client.Identifier})
	}
	for _, client := range c.Clients {
		// These go into server.cfg, where a quote or a semicolon ends a command.
		if !identifierPattern.MatchString(client.Identifier) {
			return nil, invalid("%q is not a FiveM identifier such as license:0123abcd", client.Identifier)
		}
		p.clients = append(p.clients, client.Identifier)
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	if _, err := live.ParseConfig(encoded); err != nil {
		return nil, invalid("%v", err)
	}
	return p, p.locateFiles(a, root)
}

func (p *Plan) applyServer(a Args) error {
	s := &p.config.Server
	if a.Address != "" {
		if _, _, err := net.SplitHostPort(a.Address); err != nil {
			return invalid("address must be host:port, such as 127.0.0.1:30120")
		}
		s.Address = a.Address
	}
	if s.Address == "" {
		return invalid("address is required")
	}
	switch a.Provider {
	case "":
	case "none":
		s.Provider = ""
	default:
		s.Provider = a.Provider
	}
	dir := filepath.Dir(p.configPath)
	switch s.Provider {
	case "pterodactyl":
		if s.Pterodactyl == nil {
			s.Pterodactyl = &live.PterodactylConfig{}
		}
		c := s.Pterodactyl
		moved := a.PanelURL != "" && !sameHost(c.URL, a.PanelURL)
		set(&c.URL, strings.TrimRight(a.PanelURL, "/"))
		set(&c.ServerID, a.PanelServerID)
		if c.URL == "" || c.ServerID == "" {
			return invalid("panelUrl and panelServerId are required")
		}
		p.askSecret("panelKey", &c.APIKey, filepath.Join(dir, "panel.key"), moved)
	case "txadmin":
		if s.TxAdmin == nil {
			s.TxAdmin = &live.TxAdminConfig{}
		}
		c := s.TxAdmin
		moved := a.TxAdminURL != "" && !sameHost(c.URL, a.TxAdminURL) || a.TxAdminUsername != "" && a.TxAdminUsername != c.Username
		set(&c.URL, strings.TrimRight(a.TxAdminURL, "/"))
		set(&c.Username, a.TxAdminUsername)
		if c.URL == "" || c.Username == "" {
			return invalid("txadminUrl and txadminUsername are required")
		}
		p.askSecret("txadminPassword", &c.Password, filepath.Join(dir, "txadmin.password"), moved)
	case "process":
		if s.Process == nil {
			s.Process = &live.ProcessConfig{}
		}
		c := s.Process
		set(&c.Command, a.Command)
		set(&c.Dir, a.Dir)
		if a.Args != nil {
			c.Args = a.Args
		}
		if !filepath.IsAbs(c.Command) || !isFile(c.Command) {
			return invalid("command must be the absolute path of the FXServer executable")
		}
		if !filepath.IsAbs(c.Dir) || !isDir(c.Dir) {
			return invalid("dir must be the absolute path of the server data directory")
		}
	}
	return nil
}

// askSecret adds a field to the page. A stored credential is never reused for
// another host: an agent could otherwise have it sent elsewhere.
func (p *Plan) askSecret(id string, secret *live.Secret, file string, moved bool) {
	_, err := secret.Resolve()
	known := err == nil && !moved
	if !known || secret.File != "" {
		if secret.File == "" || moved {
			*secret = live.Secret{File: file}
		}
		p.Secrets = append(p.Secrets, SecretField{ID: id, Known: known, file: secret.File})
	}
}

func (p *Plan) locateFiles(a Args, root string) error {
	p.serverCfg, p.resources = a.ServerCfg, a.ResourcesDir
	if p.serverCfg != "" && !strings.HasSuffix(strings.ToLower(p.serverCfg), ".cfg") {
		return invalid("serverCfg must name a .cfg file")
	}
	if p.config.Server.Provider == "pterodactyl" {
		p.panel = true
		return nil
	}
	if p.serverCfg != "" {
		if !filepath.IsAbs(p.serverCfg) {
			p.serverCfg = filepath.Join(root, p.serverCfg)
		}
		resolved, err := filepath.EvalSymlinks(p.serverCfg)
		if err != nil || !isFile(resolved) {
			return invalid("serverCfg %s does not exist", p.serverCfg)
		}
		p.serverCfg = resolved
		data, err := os.ReadFile(resolved)
		if err != nil {
			return invalid("serverCfg cannot be read: %v", err)
		}
		if editServerCfg(data, nil) == nil {
			return live.Errorf(live.CodeFailed, "the block managed by Lugo in %s is damaged", resolved).WithHint("Ask the user to remove the lines between the two Lugo markers.")
		}
		if p.resources == "" {
			p.resources = filepath.Join(filepath.Dir(resolved), "resources")
		}
	}
	if p.resources == "" {
		return nil
	}
	if !filepath.IsAbs(p.resources) {
		p.resources = filepath.Join(root, p.resources)
	}
	if !isDir(p.resources) {
		return invalid("the resources directory %s does not exist: set resourcesDir", p.resources)
	}
	return nil
}

func set(field *string, value string) {
	if value != "" {
		*field = value
	}
}

func sameHost(a, b string) bool {
	left, err1 := url.Parse(a)
	right, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && left.Scheme == right.Scheme && strings.EqualFold(left.Host, right.Host)
}

// Line is one effect of the plan, for the page: a message key and its value.
type Line struct{ Key, Value string }

// Summary lists everything the plan will do or allow.
func (p *Plan) Summary() []Line {
	s := p.config.Server
	lines := []Line{{"address", s.Address}}
	switch s.Provider {
	case "pterodactyl":
		lines = append(lines, Line{"panel", s.Pterodactyl.URL + " (" + s.Pterodactyl.ServerID + ")"})
	case "txadmin":
		lines = append(lines, Line{"txadmin", s.TxAdmin.URL + " (" + s.TxAdmin.Username + ")"})
	case "process":
		command, _ := json.Marshal(append([]string{s.Process.Command}, s.Process.Args...))
		lines = append(lines, Line{"process", string(command) + " – " + s.Process.Dir})
	}
	if p.config.Companion.URL != "" {
		lines = append(lines, Line{"companion", p.config.Companion.URL})
	}
	for _, client := range p.config.Clients {
		lines = append(lines, Line{"player", client.Name + " – " + client.Identifier})
	}
	switch {
	case p.panel && p.serverCfg == "":
		lines = append(lines, Line{"searchCfg", "server.cfg"}, Line{"install", companion.ResourceName})
	case p.panel:
		lines = append(lines, Line{"editCfg", p.serverCfg}, Line{"install", panelResources(p.serverCfg, p.resources)})
	default:
		if p.serverCfg != "" {
			lines = append(lines, Line{"editCfg", p.serverCfg})
		} else {
			lines = append(lines, Line{"manualCfg", "server.cfg"})
		}
		if p.resources != "" {
			lines = append(lines, Line{"install", p.resources})
		}
	}
	lines = append(lines, Line{"config", p.configPath})
	for _, workspace := range p.config.Workspaces {
		lines = append(lines, Line{"workspace", workspace})
	}
	return lines
}

// companionToken keeps the current token, so that changing something else does
// not need a server restart.
func (p *Plan) companionToken() (string, error) {
	secret := p.config.Companion.Token
	token, err := secret.Resolve()
	if err == nil {
		if !tokenPattern.MatchString(token) {
			return "", live.Errorf(live.CodeInvalid, "the companion token must have 32 to 512 characters, without spaces, quotes or semicolons")
		}
		return token, nil
	}
	if secret.File == "" {
		return "", live.Errorf(live.CodeNotConfigured, "companion token: %v", err)
	}
	random := make([]byte, 32)
	_, _ = rand.Read(random) // never fails
	token = hex.EncodeToString(random)
	return token, writePrivate(secret.File, []byte(token+"\n"))
}

// writePrivate replaces a file that only its owner can read.
func writePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return replaceFile(path, data, 0o600)
}

func replaceFile(path string, data []byte, mode os.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".lugo-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(data)
	if err = errors.Join(err, temp.Chmod(mode), temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}
