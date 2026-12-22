package fixture

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

// numMap decodes the companion's maps, which it writes as [] when empty.
type numMap map[string]float64

func (m *numMap) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte("[]")) {
		*m = numMap{}
		return nil
	}
	return json.Unmarshal(data, (*map[string]float64)(m))
}

type vec struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

func (a vec) distance(b vec) float64 {
	return math.Sqrt(math.Pow(a.X-b.X, 2) + math.Pow(a.Y-b.Y, 2) + math.Pow(a.Z-b.Z, 2))
}

type vehicleRead struct {
	NetID int64  `json:"netId"`
	Model int64  `json:"model"`
	Plate string `json:"plate"`
	Seat  *int   `json:"seat,omitempty"`
}

type frameworkRead struct {
	Name        string `json:"name"`
	CharacterID string `json:"characterId"`
	Job         struct {
		Name  string  `json:"name"`
		Grade float64 `json:"grade"`
	} `json:"job"`
	Accounts  numMap `json:"accounts"`
	Inventory numMap `json:"inventory"`
}

// playerRead is what the server reports about a declared player.
type playerRead struct {
	Position  vec            `json:"position"`
	Heading   float64        `json:"heading"`
	Health    float64        `json:"health"`
	Armour    float64        `json:"armour"`
	Bucket    int            `json:"bucket"`
	Vehicle   *vehicleRead   `json:"vehicle,omitempty"`
	Framework *frameworkRead `json:"framework,omitempty"`
}

type worldRead struct {
	Hour    int    `json:"hour"`
	Minute  int    `json:"minute"`
	Weather string `json:"weather"`
}

type fixtureFile struct {
	Name     string     `json:"name"`
	Client   string     `json:"client"`
	Created  time.Time  `json:"created"`
	Player   playerRead `json:"player"`
	World    *worldRead `json:"world,omitempty"`
	Snapshot string     `json:"snapshot,omitempty"`
	Notes    []string   `json:"notes,omitempty"`
	Tables   []string   `json:"tables,omitempty"`
}

type difference struct {
	Field string `json:"field"`
	Want  any    `json:"want"`
	Got   any    `json:"got"`
}

type step struct {
	Step string `json:"step"`
	OK   bool   `json:"ok"`
	Note string `json:"note,omitempty"`
}

// Tolerances: the game moves a player a little after any teleport and its clock
// never stops.
const (
	positionTolerance = 3.0
	headingTolerance  = 15.0
	vitalsTolerance   = 1.0
	clockTolerance    = 3
	settleAttempts    = 12
)

func angle(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 360)
	return math.Min(d, 360-d)
}

func clockGap(a, b worldRead) int {
	d := (a.Hour*60 + a.Minute - b.Hour*60 - b.Minute + 1440) % 1440
	return min(d, 1440-d)
}

// diffPlayer lists what differs between the captured and the current state.
func diffPlayer(want, got playerRead) []difference {
	var out []difference
	add := func(field string, w, g any) { out = append(out, difference{field, w, g}) }
	switch {
	case want.Vehicle != nil && (got.Vehicle == nil || got.Vehicle.NetID != want.Vehicle.NetID):
		add("vehicle", want.Vehicle, got.Vehicle)
	case want.Vehicle == nil && got.Vehicle != nil:
		add("vehicle", nil, got.Vehicle)
	}
	if want.Vehicle == nil && want.Position.distance(got.Position) > positionTolerance {
		add("position", want.Position, got.Position)
	}
	if want.Vehicle == nil && angle(want.Heading, got.Heading) > headingTolerance {
		add("heading", want.Heading, got.Heading)
	}
	if math.Abs(want.Health-got.Health) > vitalsTolerance {
		add("health", want.Health, got.Health)
	}
	if math.Abs(want.Armour-got.Armour) > vitalsTolerance {
		add("armour", want.Armour, got.Armour)
	}
	if want.Bucket != got.Bucket {
		add("bucket", want.Bucket, got.Bucket)
	}
	if want.Framework != nil {
		out = append(out, diffFramework(want.Framework, got.Framework)...)
	}
	return out
}

func diffFramework(want, got *frameworkRead) []difference {
	if got == nil || got.Name != want.Name || got.CharacterID != want.CharacterID {
		return []difference{{"framework", want.Name + " " + want.CharacterID, got}}
	}
	var out []difference
	if got.Job.Name != want.Job.Name || got.Job.Grade != want.Job.Grade {
		out = append(out, difference{"job", want.Job, got.Job})
	}
	compare := func(prefix string, w, g numMap, tolerance float64) {
		for _, key := range sortedKeys(w, g) {
			if math.Abs(w[key]-g[key]) > tolerance {
				out = append(out, difference{prefix + "." + key, w[key], g[key]})
			}
		}
	}
	compare("accounts", want.Accounts, got.Accounts, 1e-6)
	compare("inventory", want.Inventory, got.Inventory, 0)
	return out
}

func sortedKeys(a, b numMap) []string {
	set := map[string]bool{}
	for k := range a {
		set[k] = true
	}
	for k := range b {
		set[k] = true
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (f *feature) fixturePath(name string) (string, error) {
	if err := validName("fixture", name); err != nil {
		return "", err
	}
	return f.env.Artifact("fixtures", name+".json")
}

func (f *feature) loadFixture(name string) (*fixtureFile, error) {
	path, err := f.fixturePath(name)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, live.Errorf(live.CodeNotFound, "no fixture named %q", name).WithHint("fixture.list lists them.")
	}
	if err != nil {
		return nil, live.Errorf(live.CodeFailed, "cannot read the fixture: %v", err)
	}
	var file fixtureFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, live.Errorf(live.CodeFailed, "fixture %q is corrupt: %v", name, err)
	}
	return &file, nil
}

func (f *feature) readPlayer(ctx context.Context, identifier string) (playerRead, error) {
	var read playerRead
	err := f.server(ctx, "fixture.read", map[string]any{"identifier": identifier}, &read)
	return read, err
}

func (f *feature) readWorld(ctx context.Context, client string) (*worldRead, error) {
	var w worldRead
	if err := f.clientCall(ctx, client, "fixture.world", map[string]any{}, &w); err != nil {
		return nil, err
	}
	return &w, nil
}

type captureArgs struct {
	clientArgs
	Name   string  `json:"name"`
	Tables []scope `json:"tables"`
}

type captureResult struct {
	Name     string          `json:"name"`
	Client   string          `json:"client"`
	Replaced bool            `json:"replaced"`
	Player   playerRead      `json:"player"`
	World    *worldRead      `json:"world,omitempty"`
	Snapshot *snapshotResult `json:"snapshot,omitempty"`
	Notes    []string        `json:"notes,omitempty"`
}

func (f *feature) capture(ctx context.Context, raw json.RawMessage) (any, error) {
	var a captureArgs
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	path, err := f.fixturePath(a.Name)
	if err != nil {
		return nil, err
	}
	client, identifier, err := f.identity(a.Client)
	if err != nil {
		return nil, err
	}
	player, err := f.readPlayer(ctx, identifier)
	if err != nil {
		return nil, err
	}
	file := fixtureFile{Name: a.Name, Client: client, Created: time.Now().UTC(), Player: player}
	if player.Framework == nil {
		file.Notes = append(file.Notes, "no framework state was captured: no supported framework is running or no character is loaded")
	}
	if file.World, err = f.readWorld(ctx, client); err != nil {
		file.Notes = append(file.Notes, "weather and time were not captured: "+live.AsError(err).Message)
	}
	result := &captureResult{Name: a.Name, Client: client}
	if len(a.Tables) > 0 {
		file.Snapshot = "fixture-" + a.Name
		for _, t := range a.Tables {
			file.Tables = append(file.Tables, t.Table)
		}
		if result.Snapshot, err = f.takeSnapshot(ctx, snapshotArgs{Name: file.Snapshot, Tables: a.Tables}); err != nil {
			return nil, err
		}
	}
	_, statErr := os.Stat(path)
	result.Replaced = statErr == nil
	if err := writeJSON(path, file); err != nil {
		return nil, live.Errorf(live.CodeFailed, "cannot write the fixture: %v", err)
	}
	result.Player, result.World, result.Notes = file.Player, file.World, file.Notes
	f.note(live.KindState, "fixture.capture", fmt.Sprintf("fixture %s captured for %s", a.Name, client))
	return result, nil
}

type resetArgs struct {
	clientArgs
	Name string `json:"name"`
}

type resetResult struct {
	Name        string       `json:"name"`
	Client      string       `json:"client"`
	Verified    bool         `json:"verified"`
	Steps       []step       `json:"steps"`
	Differences []difference `json:"differences"`
	Warnings    []string     `json:"warnings,omitempty"`
}

func (f *feature) reset(ctx context.Context, raw json.RawMessage) (any, error) {
	var a resetArgs
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	file, err := f.loadFixture(a.Name)
	if err != nil {
		return nil, err
	}
	if a.Client == "" {
		a.Client = file.Client
	}
	client, identifier, err := f.identity(a.Client)
	if err != nil {
		return nil, err
	}
	result := &resetResult{Name: a.Name, Client: client}
	record := func(name string, err error) {
		s := step{Step: name, OK: err == nil}
		if err != nil {
			s.Note = live.AsError(err).Message
		}
		result.Steps = append(result.Steps, s)
	}
	if file.Snapshot != "" {
		restored, err := f.restoreSnapshot(ctx, file.Snapshot)
		record("database", err)
		if restored != nil {
			result.Warnings = append(result.Warnings, restored.Warnings...)
			if !restored.Verified {
				record("database verification", errors.New("the tables differ from the snapshot after the restore"))
			}
		}
	}

	var applied struct {
		Steps   []step `json:"steps"`
		Vehicle bool   `json:"vehicle"`
	}
	err = f.server(ctx, "fixture.apply", map[string]any{"identifier": identifier, "state": file.Player}, &applied)
	record("server state", err)
	result.Steps = append(result.Steps, applied.Steps...)
	if file.Snapshot != "" && file.Player.Framework != nil {
		result.Warnings = append(result.Warnings, "The live framework state was restored after the database. It is the authoritative one while the player stays connected; the database rows of this player may be overwritten on the next save.")
	}

	vitals := map[string]any{"health": file.Player.Health, "armour": file.Player.Armour}
	record("health and armour", f.clientCall(ctx, client, "fixture.vitals", vitals, nil))
	if !applied.Vehicle && file.Player.Vehicle == nil {
		p := file.Player.Position
		record("position", f.env.CallAs(ctx, "player.teleport", map[string]any{"client": client, "x": p.X, "y": p.Y, "z": p.Z, "heading": file.Player.Heading}, nil))
	}
	if w := file.World; w != nil {
		args := map[string]any{"client": client, "hour": w.Hour, "minute": w.Minute}
		if w.Weather != "" {
			args["weather"] = strings.ToUpper(w.Weather)
		}
		record("weather and time", f.env.CallAs(ctx, "world.set", args, nil))
	}

	// Frameworks and the game apply some changes a moment later: poll until the
	// state matches, for a bounded time, and report what still differs.
	var now playerRead
	for attempt := 0; attempt < settleAttempts; attempt++ {
		if now, err = f.readPlayer(ctx, identifier); err != nil {
			return nil, err
		}
		result.Differences = diffPlayer(file.Player, now)
		if len(result.Differences) == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(f.poll):
		}
	}
	if file.World != nil {
		if w, err := f.readWorld(ctx, client); err != nil {
			record("world verification", err)
		} else {
			if file.World.Weather != "" && w.Weather != file.World.Weather {
				result.Differences = append(result.Differences, difference{"weather", file.World.Weather, w.Weather})
			}
			if clockGap(*file.World, *w) > clockTolerance {
				result.Differences = append(result.Differences, difference{"time", fmt.Sprintf("%02d:%02d", file.World.Hour, file.World.Minute), fmt.Sprintf("%02d:%02d", w.Hour, w.Minute)})
			}
		}
	}
	if result.Differences == nil {
		result.Differences = []difference{}
	}
	result.Verified = len(result.Differences) == 0
	for _, s := range result.Steps {
		result.Verified = result.Verified && s.OK
	}
	f.note(live.KindState, "fixture.reset", fmt.Sprintf("fixture %s restored for %s, verified=%t, %d differences", a.Name, client, result.Verified, len(result.Differences)))
	return result, nil
}

func (f *feature) fixtureDir() (string, error) {
	path, err := f.env.Artifact("fixtures", "x.json")
	return filepath.Dir(path), err
}

func (f *feature) list(context.Context, json.RawMessage) (any, error) {
	dir, err := f.fixtureDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	list := []map[string]any{}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() {
			continue
		}
		file, err := f.loadFixture(name)
		if err != nil {
			continue
		}
		list = append(list, map[string]any{"name": name, "client": file.Client, "created": file.Created, "tables": file.Tables, "world": file.World != nil, "framework": file.Player.Framework != nil})
	}
	sort.Slice(list, func(i, j int) bool { return list[i]["name"].(string) < list[j]["name"].(string) })
	return map[string]any{"fixtures": list}, nil
}

func (f *feature) deleteFixture(_ context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		Name string `json:"name"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	file, err := f.loadFixture(a.Name)
	if err != nil {
		return nil, err
	}
	path, _ := f.fixturePath(a.Name)
	if err := os.Remove(path); err != nil {
		return nil, live.Errorf(live.CodeFailed, "cannot delete the fixture: %v", err)
	}
	if file.Snapshot != "" {
		if p, err := f.snapshotPath(file.Snapshot); err == nil {
			os.Remove(p)
		}
	}
	return map[string]any{"deleted": a.Name, "snapshotDeleted": file.Snapshot != ""}, nil
}

func (f *feature) fixtureActions() []live.Action {
	name := `"name":{"type":"string","description":"Letters, digits, dot, dash and underscore."}`
	return []live.Action{
		{
			Name: "fixture.capture", Timeout: longTimeout,
			Input: object(`"name"`, clientProperty+","+name+`,"tables":{"type":"array","maxItems":50,"description":"Database tables to snapshot with it, as in db.snapshot (parent tables first).","items":{"type":"object","additionalProperties":false,"required":["table"],"properties":{"table":{"type":"string"},"where":{"type":"object","description":"Equality filter per column."}}}}`),
			Run:   f.capture,
		},
		{
			Name: "fixture.reset", Timeout: longTimeout,
			Input: object(`"name"`, clientProperty+","+name),
			Run:   f.reset,
		},
		{Name: "fixture.list", ReadOnly: true, Input: object("", ""), Run: f.list},
		{Name: "fixture.delete", Input: object(`"name"`, name), Run: f.deleteFixture},
	}
}
