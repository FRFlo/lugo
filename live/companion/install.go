package companion

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/FRFlo/lugo/live"
)

//go:embed resource
var resourceFS embed.FS

// Marker proves that a directory was created by this installer.
const Marker = ".lugo_companion"

// ResourceName is the name of the resource and of its directory.
const ResourceName = resourceName

var markerText = []byte("Installed by Lugo companion.install. Remove this file to stop Lugo from updating the directory.\n")

var versionPattern = regexp.MustCompile(`(?m)^version\s+'([^']+)'`)

func embeddedVersion() string {
	data, err := resourceFS.ReadFile("resource/fxmanifest.lua")
	if err != nil {
		return ""
	}
	if m := versionPattern.FindSubmatch(data); m != nil {
		return string(m[1])
	}
	return ""
}

type installArgs struct {
	Dir       string `json:"dir"`
	Overwrite bool   `json:"overwrite"`
}

// InstallResult lists what an installation changed.
type InstallResult struct {
	Path      string   `json:"path"`
	Created   []string `json:"created"`
	Updated   []string `json:"updated"`
	Unchanged int      `json:"unchanged"`
	// Outdated files differ from this Lugo version and were left alone.
	Outdated []string `json:"outdated"`
	// Extra files are not part of the resource and were left alone.
	Extra     []string `json:"extra"`
	ServerCfg []string `json:"serverCfg"`
	Note      string   `json:"note"`
}

func (s *service) install(_ context.Context, raw json.RawMessage) (any, error) {
	var a installArgs
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	if s.env.Workspace == nil || s.env.Workspace.Root() == "" {
		return nil, live.Errorf(live.CodeNotConfigured, "no workspace is open: companion.install needs a workspace root")
	}
	rel := filepath.FromSlash(strings.TrimSpace(a.Dir))
	if a.Dir == "" || !filepath.IsLocal(rel) {
		return nil, live.Errorf(live.CodeInvalid, "dir must be a path inside the workspace, such as resources/[local]")
	}
	result, err := Install(s.env.Workspace.Root(), rel, a.Overwrite)
	if err != nil {
		return nil, err
	}
	result.ServerCfg = s.serverCfg()
	result.Note = "Lugo did not edit server.cfg: add the lines above yourself, before any resource that should be traced, then restart the server or run ensure lugo_companion. The guided setup (lugo_setup_apply) can do it for you. Optional full trace: put shared_script '@lugo_companion/trace.lua' first in the fxmanifest of a resource to observe."
	if len(result.Outdated) > 0 {
		result.Note = "Some files differ from this Lugo version: call again with overwrite true to update them. " + result.Note
	}
	return result, nil
}

// Files returns the resource by slash-separated path, with its marker.
func Files() (map[string][]byte, error) {
	files := map[string][]byte{Marker: markerText}
	err := fs.WalkDir(resourceFS, "resource", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := resourceFS.ReadFile(name)
		files[strings.TrimPrefix(name, "resource/")] = data
		return err
	})
	return files, err
}

// Install writes the resource into root/rel/lugo_companion. Only a directory
// made by an earlier installation is ever written to.
func Install(root, rel string, overwrite bool) (*InstallResult, error) {
	target := filepath.Join(root, rel, resourceName)
	if err := checkPath(root, filepath.Join(rel, resourceName)); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(target); err == nil {
		if !info.IsDir() {
			return nil, live.Errorf(live.CodeNotAllowed, "%s exists and is not a directory", target)
		}
		if _, err := os.Lstat(filepath.Join(target, Marker)); err != nil {
			entries, _ := os.ReadDir(target)
			if len(entries) > 0 {
				return nil, live.Errorf(live.CodeNotAllowed, "%s exists and was not installed by Lugo; refusing to write into it", target).
					WithHint("Choose another dir, or remove or rename that directory yourself.")
			}
		}
	}
	result := &InstallResult{Path: target, Created: []string{}, Updated: []string{}, Outdated: []string{}, Extra: []string{}}
	managed := map[string]bool{}
	err := fs.WalkDir(resourceFS, "resource", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		relName := strings.TrimPrefix(name, "resource/")
		managed[relName] = true
		want, err := resourceFS.ReadFile(name)
		if err != nil {
			return err
		}
		dest := filepath.Join(target, filepath.FromSlash(relName))
		if err := checkPath(root, filepath.Join(rel, resourceName, filepath.FromSlash(relName))); err != nil {
			return err
		}
		have, err := os.ReadFile(dest)
		switch {
		case err == nil && bytes.Equal(have, want):
			result.Unchanged++
			return nil
		case err == nil && !overwrite:
			result.Outdated = append(result.Outdated, relName)
			return nil
		case err == nil:
			result.Updated = append(result.Updated, relName)
		case os.IsNotExist(err):
			result.Created = append(result.Created, relName)
		default:
			return err
		}
		return writeFile(dest, want)
	})
	if err != nil {
		return nil, asInstallError(err)
	}
	if err := writeFile(filepath.Join(target, Marker), markerText); err != nil {
		return nil, asInstallError(err)
	}
	_ = filepath.WalkDir(target, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		relName, _ := filepath.Rel(target, name)
		relName = filepath.ToSlash(relName)
		if !managed[relName] && relName != Marker {
			result.Extra = append(result.Extra, relName)
		}
		return nil
	})
	slices.Sort(result.Extra)
	return result, nil
}

func asInstallError(err error) error {
	if e := live.AsError(err); e.Code != live.CodeFailed {
		return e
	}
	return live.Errorf(live.CodeFailed, "install failed: %v", err)
}

// serverCfg returns the lines to add, without the secret itself.
func (s *service) serverCfg() []string {
	token := s.env.Config.Companion.Token
	source := "the companion token secret"
	switch {
	case token.Env != "":
		source = "the environment variable " + token.Env
	case token.File != "":
		source = "the content of the file " + token.File
	}
	var identifiers []string
	for _, client := range s.env.Config.Clients {
		identifiers = append(identifiers, client.Identifier)
	}
	return ServerCfg("<value of "+source+", at least 32 characters>", identifiers)
}

// ServerCfg returns the lines that enable the companion.
func ServerCfg(token string, identifiers []string) []string {
	return []string{
		`set lugo_token "` + token + `"`,
		`set lugo_clients "` + strings.Join(identifiers, ",") + `"`,
		"add_ace resource." + resourceName + " command allow",
		"ensure " + resourceName,
	}
}

// checkPath refuses symlinks on every existing component below root.
func checkPath(root, rel string) error {
	current := root
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return live.Errorf(live.CodeNotAllowed, "%s is a symbolic link; refusing to write through it", path.Clean(filepath.ToSlash(current)))
		}
	}
	return nil
}

// writeFile replaces a file atomically, in a directory made for the occasion.
func writeFile(dest string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(dest), ".lugo-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(temp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(temp.Name(), dest)
}
