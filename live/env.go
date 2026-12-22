package live

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
)

func bytesReader(data []byte) io.Reader { return bytes.NewReader(data) }

// Caller calls a method of the lugo_companion resource. Client methods need the
// declared client's name; server methods ignore it. out may be nil.
type Caller interface {
	Server(ctx context.Context, method string, params, out any) error
	Client(ctx context.Context, client, method string, params, out any) error
}

// Workspace gives features the static facts Lugo already indexed.
type Workspace interface {
	Root() string
	// Resources lists the indexed FiveM resources.
	Resources() []Resource
	// Symbols lists events, exports, commands, NUI callbacks and state bags.
	Symbols() []Symbol
	// ResourceOf maps a workspace-relative path to its resource name, or "".
	ResourceOf(path string) string
	// Resolve maps a runtime script location such as "@garage/client/main.lua"
	// or "garage/client/main.lua" to a workspace-relative path, or "".
	Resolve(runtimePath string) string
}

// Resource is an indexed FiveM resource.
type Resource struct {
	Name         string   `json:"name"`
	Path         string   `json:"path"`
	Dependencies []string `json:"dependencies,omitempty"`
}

// Symbol is one literal runtime name found in the source.
type Symbol struct {
	Kind      string `json:"kind"` // as reported by lugo_fivem_contracts
	Name      string `json:"name"`
	Direction string `json:"direction,omitempty"`
	Profile   string `json:"profile,omitempty"`
	Resource  string `json:"resource,omitempty"`
	File      string `json:"file"`
	Line      int    `json:"line"`
}

// Env is what every feature receives.
type Env struct {
	Config    *Config
	Registry  *Registry
	Timeline  *Timeline
	Companion Caller
	Workspace Workspace
	// Context ends with the MCP server. Background readers must stop with it.
	Context context.Context
	// Closing holds what must end before live control may start again, such as
	// a server process started by Lugo.
	Closing sync.WaitGroup
}

// Feature registers the actions of one package and starts its background work.
// It must not connect eagerly: the server and the game may start later.
type Feature func(*Env) error

// Artifact returns a new file path in DataDir/kind, creating the directory
// for the current user only. name must be a plain file name.
func (e *Env) Artifact(kind, name string) (string, error) {
	if !filepath.IsLocal(kind) || name != filepath.Base(name) || !filepath.IsLocal(name) {
		return "", Errorf(CodeInvalid, "invalid artifact name %q", name)
	}
	dir := filepath.Join(e.Config.DataDir, kind)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// CallAs runs an action and decodes its result into out.
func (e *Env) CallAs(ctx context.Context, action string, args, out any) error {
	data, err := json.Marshal(args)
	if err != nil {
		return err
	}
	result, err := e.Registry.Call(ctx, action, data)
	if err != nil || out == nil {
		return err
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, out)
}
