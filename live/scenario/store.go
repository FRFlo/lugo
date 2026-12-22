package scenario

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/FRFlo/lugo/live"
)

const maxScenarioBytes = 256 << 10

// dir returns the scenario directory, optionally creating it. It never
// follows a symlink, so a repository cannot redirect reads or writes elsewhere.
func (f *feature) dir(create bool) (string, error) {
	current := f.env.Workspace.Root()
	if current == "" {
		return "", live.Errorf(live.CodeNotConfigured, "no workspace is open")
	}
	for _, part := range strings.Split(filepath.ToSlash(f.env.Config.ScenarioDir), "/") {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) && create {
			if err = os.Mkdir(current, 0o755); err == nil {
				info, err = os.Lstat(current)
			}
		}
		switch {
		case err != nil:
			return "", err
		case info.Mode()&fs.ModeSymlink != 0 || !info.IsDir():
			return "", live.Errorf(live.CodeNotAllowed, "%s must be a real directory, not a link", part)
		}
	}
	return current, nil
}

func checkName(name string) error {
	if !namePattern.MatchString(name) {
		return live.Errorf(live.CodeInvalid, "invalid scenario name %q: use letters, digits, dash and underscore", name)
	}
	return nil
}

func (f *feature) read(name string) (*Scenario, []byte, error) {
	if err := checkName(name); err != nil {
		return nil, nil, err
	}
	dir, err := f.dir(false)
	if err != nil {
		return nil, nil, notFound(err, name)
	}
	path := filepath.Join(dir, name+".json")
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, notFound(err, name)
	}
	if !info.Mode().IsRegular() || info.Size() > maxScenarioBytes {
		return nil, nil, live.Errorf(live.CodeNotAllowed, "scenario %q is not a regular file of at most %d bytes", name, maxScenarioBytes)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxScenarioBytes))
	if err != nil {
		return nil, nil, err
	}
	sc, err := parseScenario(data)
	if err != nil {
		return nil, nil, err
	}
	if sc.Name == "" {
		sc.Name = name
	}
	return sc, data, nil
}

func notFound(err error, name string) error {
	if errors.Is(err, fs.ErrNotExist) {
		return live.Errorf(live.CodeNotFound, "scenario %q does not exist", name)
	}
	return err
}

// write stores the scenario atomically. Without replace an existing scenario is never touched.
func (f *feature) write(name string, sc *Scenario, replace bool) (string, error) {
	if err := checkName(name); err != nil {
		return "", err
	}
	sc.Name = name
	if err := sc.validate(f.actions()); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(sc, "", "  ")
	if err != nil {
		return "", err
	}
	if len(data) > maxScenarioBytes {
		return "", live.Errorf(live.CodeInvalid, "a scenario file is limited to %d bytes", maxScenarioBytes)
	}
	dir, err := f.dir(true)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name+".json")
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return "", live.Errorf(live.CodeNotAllowed, "%s is not a regular file", name)
		}
		if !replace {
			return "", live.Errorf(live.CodeInvalid, "scenario %q already exists", name).WithHint("Set replace to true to overwrite it.")
		}
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(append(data, '\n')); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if replace {
		err = os.Rename(tmp.Name(), path)
	} else if err = os.Link(tmp.Name(), path); errors.Is(err, fs.ErrExist) {
		return "", live.Errorf(live.CodeInvalid, "scenario %q already exists", name).WithHint("Set replace to true to overwrite it.")
	} else if err != nil {
		err = os.Rename(tmp.Name(), path)
	}
	return path, err
}

type scenarioInfo struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Resources   []string `json:"resources,omitempty"`
	Steps       int      `json:"steps,omitempty"`
	Error       string   `json:"error,omitempty"`
}

// list returns the saved scenarios, unreadable ones included with their error.
func (f *feature) list() ([]scenarioInfo, []*Scenario, error) {
	dir, err := f.dir(false)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	var infos []scenarioInfo
	var scenarios []*Scenario
	for _, entry := range entries {
		name, isJSON := strings.CutSuffix(entry.Name(), ".json")
		if !isJSON || !entry.Type().IsRegular() || checkName(name) != nil {
			continue
		}
		sc, _, err := f.read(name)
		if err != nil {
			infos = append(infos, scenarioInfo{Name: name, Error: live.AsError(err).Message})
			continue
		}
		infos = append(infos, scenarioInfo{name, sc.Description, sc.Resources, len(sc.Steps), ""})
		scenarios = append(scenarios, sc)
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	return infos, scenarios, nil
}

func (f *feature) remove(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	dir, err := f.dir(false)
	if err != nil {
		return notFound(err, name)
	}
	path := filepath.Join(dir, name+".json")
	if info, err := os.Lstat(path); err != nil {
		return notFound(err, name)
	} else if !info.Mode().IsRegular() {
		return live.Errorf(live.CodeNotAllowed, "%s is not a regular file", name)
	}
	return os.Remove(path)
}
