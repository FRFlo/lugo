package live

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ConfigEnv names the configuration file. Without it, the file written by the
// guided setup in the user's home directory is used. The file is never
// discovered inside a workspace: a cloned repository must not be able to start
// processes or reach a server by shipping a configuration.
const ConfigEnv = "LUGO_LIVE_CONFIG"

// ConfigOff as the value of ConfigEnv disables live control and its setup.
const ConfigOff = "off"

// Secret references a credential without storing it in the configuration.
type Secret struct {
	Env  string `json:"env,omitempty"`
	File string `json:"file,omitempty"`
}

// Resolve reads the credential. Errors never contain its value.
func (s Secret) Resolve() (string, error) {
	switch {
	case s.Env != "" && s.File != "":
		return "", errors.New("secret must set either env or file, not both")
	case s.Env != "":
		if value := strings.TrimSpace(os.Getenv(s.Env)); value != "" {
			return value, nil
		}
		return "", fmt.Errorf("environment variable %s is empty", s.Env)
	case s.File != "":
		data, err := os.ReadFile(s.File)
		if err != nil {
			return "", fmt.Errorf("read secret file: %w", err)
		}
		if value := strings.TrimSpace(string(data)); value != "" {
			return value, nil
		}
		return "", fmt.Errorf("secret file %s is empty", s.File)
	}
	return "", errors.New("secret is not configured")
}

// Config is the content of the file named by LUGO_LIVE_CONFIG.
type Config struct {
	// Environment must be "development". It is a deliberate statement by the
	// user that everything listed below may be controlled by an agent.
	Environment string `json:"environment"`
	// Workspaces lists the directories where live control is active. Empty
	// means every workspace. The guided setup always fills it, because its file
	// is found without any variable.
	Workspaces []string        `json:"workspaces,omitempty"`
	Server     ServerConfig    `json:"server"`
	Companion  CompanionConfig `json:"companion"`
	Clients    []ClientConfig  `json:"clients"`
	Limits     LimitsConfig    `json:"limits"`
	// Tools limits which actions become MCP tools, by feature ("player") or
	// action ("server.command"), for clients that accept few tools. Scenarios
	// can still use every action. Empty exposes everything.
	Tools []string `json:"tools,omitempty"`
	// DataDir receives captures, videos, snapshots and reports.
	// It defaults to a lugo-live directory in the user cache directory.
	DataDir string `json:"dataDir,omitempty"`
	// ScenarioDir is workspace-relative and defaults to ".lugo/scenarios".
	ScenarioDir string `json:"scenarioDir,omitempty"`
}

// ServerConfig selects how the FXServer process is controlled.
type ServerConfig struct {
	// Provider is "pterodactyl" (also Pelican), "txadmin", "process" or "".
	Provider string `json:"provider,omitempty"`
	// Address is the game endpoint, such as 127.0.0.1:30120.
	Address     string             `json:"address,omitempty"`
	Pterodactyl *PterodactylConfig `json:"pterodactyl,omitempty"`
	TxAdmin     *TxAdminConfig     `json:"txadmin,omitempty"`
	Process     *ProcessConfig     `json:"process,omitempty"`
}

type PterodactylConfig struct {
	URL      string `json:"url"`
	ServerID string `json:"serverId"`
	APIKey   Secret `json:"apiKey"`
}

type TxAdminConfig struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password Secret `json:"password"`
}

// ProcessConfig starts a local FXServer directly, without a shell.
type ProcessConfig struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Dir     string   `json:"dir,omitempty"`
}

// CompanionConfig locates the lugo_companion resource.
type CompanionConfig struct {
	// URL defaults to http://<server.address>/lugo_companion for a local server.
	URL   string `json:"url,omitempty"`
	Token Secret `json:"token"`
}

// ClientConfig describes one declared tester. The first one is the default.
type ClientConfig struct {
	Name string `json:"name"`
	// Identifier is a FiveM identifier such as license:abc. Only declared
	// identifiers may be observed or controlled.
	Identifier string `json:"identifier"`
	// Game is how to start the game; empty uses the fivem:// protocol handler.
	Game string `json:"game,omitempty"`
	// DevToolsURL defaults to http://127.0.0.1:13172 (CEF remote debugging).
	DevToolsURL string `json:"devToolsUrl,omitempty"`
	// ConsoleAddress defaults to 127.0.0.1:29200 (FiveM DevCon).
	ConsoleAddress string `json:"consoleAddress,omitempty"`
	// Agent is set when the game runs on another computer, where
	// "lugo --live-agent" is listening.
	Agent *RemoteAgentConfig `json:"agent,omitempty"`
}

type RemoteAgentConfig struct {
	URL   string `json:"url"`
	Token Secret `json:"token"`
}

// LimitsConfig bounds one agent task. Zero selects the default.
type LimitsConfig struct {
	MaxActions       int `json:"maxActions,omitempty"`
	MaxRestarts      int `json:"maxRestarts,omitempty"`
	MaxMinutes       int `json:"maxMinutes,omitempty"`
	ActionTimeoutSec int `json:"actionTimeoutSec,omitempty"`
}

// ActionTimeout is the default deadline of a single action.
func (l LimitsConfig) ActionTimeout() time.Duration {
	return time.Duration(l.ActionTimeoutSec) * time.Second
}

// ConfigPath returns the configuration file and whether ConfigEnv names it.
// It is empty when live control is turned off or there is no home directory.
func ConfigPath() (path string, explicit bool) {
	switch path := os.Getenv(ConfigEnv); path {
	case "":
	case ConfigOff:
		return "", true
	default:
		return path, true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	return filepath.Join(home, ".lugo", "live.json"), false
}

// LoadConfig returns nil without error when live control is not enabled.
func LoadConfig() (*Config, error) {
	path, explicit := ConfigPath()
	if path == "" {
		return nil, nil
	}
	source := path
	if explicit {
		source = ConfigEnv
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !explicit && errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	config, err := ParseConfig(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	return config, nil
}

// Covers reports whether live control is active in a workspace.
func (c *Config) Covers(root string) bool {
	if len(c.Workspaces) == 0 {
		return true
	}
	root = realPath(root)
	return slices.ContainsFunc(c.Workspaces, func(dir string) bool {
		if !filepath.IsAbs(dir) {
			return false
		}
		rel, err := filepath.Rel(realPath(dir), root)
		return err == nil && filepath.IsLocal(rel)
	})
}

func realPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// ParseConfig decodes, completes and validates a configuration.
func ParseConfig(data []byte) (*Config, error) {
	var c Config
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil {
		return nil, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("configuration must contain a single JSON object")
	}
	if c.Environment != "development" {
		return nil, errors.New(`environment must be "development": live control must not target a production server`)
	}
	// A remote server has no safe default: plain HTTP would show the token.
	if host, _, err := net.SplitHostPort(c.Server.Address); c.Companion.URL == "" && err == nil && IsLoopback(host) {
		c.Companion.URL = "http://" + c.Server.Address + "/lugo_companion"
	}
	c.Companion.URL = strings.TrimRight(c.Companion.URL, "/")
	endpoints := map[string]string{"companion.url": c.Companion.URL}
	switch c.Server.Provider {
	case "":
	case "pterodactyl":
		if c.Server.Pterodactyl == nil {
			return nil, errors.New("server.pterodactyl is required")
		}
		endpoints["server.pterodactyl.url"] = c.Server.Pterodactyl.URL
	case "txadmin":
		if c.Server.TxAdmin == nil {
			return nil, errors.New("server.txadmin is required")
		}
		endpoints["server.txadmin.url"] = c.Server.TxAdmin.URL
	case "process":
		if c.Server.Process == nil || c.Server.Process.Command == "" {
			return nil, errors.New("server.process.command is required")
		}
	default:
		return nil, fmt.Errorf("unknown server.provider %q", c.Server.Provider)
	}
	seen := map[string]bool{}
	for i := range c.Clients {
		client := &c.Clients[i]
		if client.Name == "" || seen[client.Name] {
			return nil, fmt.Errorf("clients[%d].name must be set and unique", i)
		}
		seen[client.Name] = true
		if !strings.Contains(client.Identifier, ":") {
			return nil, fmt.Errorf("clients[%d].identifier must be a FiveM identifier such as license:abc", i)
		}
		if client.DevToolsURL == "" {
			client.DevToolsURL = "http://127.0.0.1:13172"
		}
		if client.ConsoleAddress == "" {
			client.ConsoleAddress = "127.0.0.1:29200"
		}
		if client.Agent != nil {
			endpoints[fmt.Sprintf("clients[%d].agent.url", i)] = client.Agent.URL
		}
	}
	for field, raw := range endpoints {
		if raw == "" && field == "companion.url" {
			continue
		}
		if err := ValidateEndpoint(raw); err != nil {
			return nil, fmt.Errorf("%s: %w", field, err)
		}
	}
	setDefault(&c.Limits.MaxActions, 2000)
	setDefault(&c.Limits.MaxRestarts, 30)
	setDefault(&c.Limits.MaxMinutes, 240)
	setDefault(&c.Limits.ActionTimeoutSec, 60)
	if c.ScenarioDir == "" {
		c.ScenarioDir = ".lugo/scenarios"
	}
	if !filepath.IsLocal(filepath.FromSlash(c.ScenarioDir)) {
		return nil, errors.New("scenarioDir must be relative to the workspace")
	}
	if c.DataDir == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			cache = os.TempDir()
		}
		c.DataDir = filepath.Join(cache, "lugo-live")
	}
	return &c, nil
}

func setDefault(value *int, fallback int) {
	if *value <= 0 {
		*value = fallback
	}
}

// ValidateEndpoint rejects endpoints that would send a credential in clear
// text over a network. Plain HTTP is accepted on the loopback only, which
// includes SSH tunnels.
func ValidateEndpoint(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("must be an absolute URL without credentials")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" && IsLoopback(u.Hostname()) {
		return nil
	}
	return errors.New("must use https, or http on the loopback (use an SSH tunnel for a remote server)")
}

// IsLoopback reports whether host designates this computer.
func IsLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Exposes reports whether an action becomes an MCP tool. Status, stop and
// timeline always do: they are how an agent and its user stay in control.
func (c *Config) Exposes(action string) bool {
	feature, _, _ := strings.Cut(action, ".")
	return len(c.Tools) == 0 || feature == "live" || slices.Contains(c.Tools, feature) || slices.Contains(c.Tools, action)
}

// Client returns the named tester, or the first one when name is empty.
func (c *Config) Client(name string) (*ClientConfig, error) {
	if len(c.Clients) == 0 {
		return nil, Errorf(CodeNotConfigured, "no client is declared in the live configuration").
			WithHint("Once the player is connected, the server console command lugo_players gives its identifier. Then call lugo_setup_apply with clients.")
	}
	if name == "" {
		return &c.Clients[0], nil
	}
	for i := range c.Clients {
		if c.Clients[i].Name == name {
			return &c.Clients[i], nil
		}
	}
	return nil, Errorf(CodeNotAllowed, "client %q is not declared in the live configuration", name)
}
