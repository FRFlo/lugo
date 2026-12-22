package player

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// outcome is what testdata/harness.lua prints. Results are decoded strictly
// into the Go types, so a field drift between Lua and Go fails here.
type outcome struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	World struct {
		Frozen       bool `json:"frozen"`
		Fade         string
		Focus        bool
		Scene        bool
		Position     Vec
		Entities     int
		Requested    int
		Released     int
		TasksCleared int `json:"tasksCleared"`
		Stopped      int
		Task         bool
		Records      int
	} `json:"world"`
}

func findLua(t *testing.T) string {
	t.Helper()
	candidates := []string{os.Getenv("LUGO_LUA"), "lua5.4", "lua"}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if path, err := exec.LookPath(candidate); err == nil {
			return path
		}
	}
	t.Skip("no Lua 5.4 interpreter: set LUGO_LUA")
	return ""
}

// run executes one scenario under real Lua with mocked natives.
func run(t *testing.T, scenario string) (outcome, map[string]json.RawMessage) {
	t.Helper()
	lua := findLua(t)
	resource, err := filepath.Abs("../companion/resource")
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(lua, filepath.Join("testdata", "harness.lua"), resource, scenario)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: lua failed: %v\n%s", scenario, err, stderr.String())
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("%s: lua did not finish", scenario)
	}
	var out outcome
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("%s: bad output %q: %v", scenario, stdout.String(), err)
	}
	var extra map[string]json.RawMessage
	_ = json.Unmarshal(stdout.Bytes(), &extra)
	return out, extra
}

// decode strictly decodes a Lua result into the Go type.
func decode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var value T
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("result %s does not fit %T: %v", raw, value, err)
	}
	return value
}

func succeed[T any](t *testing.T, scenario string) (T, outcome) {
	t.Helper()
	out, _ := run(t, scenario)
	if out.Error != nil {
		t.Fatalf("%s failed: %+v", scenario, *out.Error)
	}
	return decode[T](t, out.Result), out
}

func fails(t *testing.T, scenario, code string) outcome {
	t.Helper()
	out, _ := run(t, scenario)
	if out.Error == nil || out.Error.Code != code {
		t.Fatalf("%s: error = %+v, result %s, want %s", scenario, out.Error, out.Result, code)
	}
	return out
}

// restored checks the player was handed back as found: unfrozen, screen faded
// in, no streaming focus left behind.
func restored(t *testing.T, out outcome) {
	t.Helper()
	if out.World.Frozen || out.World.Fade != "in" || out.World.Focus || out.World.Scene {
		t.Errorf("state not restored: %+v", out.World)
	}
}

func TestLuaTeleport(t *testing.T) {
	result, out := succeed[teleportResult](t, "teleport_ground")
	if !result.Confirmed || result.GroundZ == nil || *result.GroundZ != 40 || result.Position != (Vec{300, -200, 41}) || result.Heading != 45 {
		t.Errorf("result = %+v", result)
	}
	restored(t, out)

	result, out = succeed[teleportResult](t, "teleport_given_z")
	if !result.Confirmed || result.GroundZ != nil || result.Position.Z != 55 {
		t.Errorf("given z: %+v", result)
	}
	restored(t, out)

	result, _ = succeed[teleportResult](t, "teleport_vehicle")
	if !result.WithVehicle || !result.Confirmed {
		t.Errorf("vehicle: %+v", result)
	}
}

func TestLuaTeleportFailuresRestoreTheState(t *testing.T) {
	for scenario, code := range map[string]string{
		"teleport_no_ground":         "not_found",
		"teleport_collision_timeout": "timeout",
		"teleport_cancel":            "stopped",
	} {
		out := fails(t, scenario, code)
		restored(t, out)
		if out.World.Position != (Vec{10, 20, 30}) {
			t.Errorf("%s: the player was left at %+v", scenario, out.World.Position)
		}
	}
}

func TestLuaMove(t *testing.T) {
	for scenario, want := range map[string]string{
		"move_arrived":      "arrived",
		"move_stuck":        "stuck",
		"move_timeout":      "timeout",
		"move_dead":         "dead",
		"move_drive":        "arrived",
		"move_left_vehicle": "left_vehicle",
	} {
		result, out := succeed[moveResult](t, scenario)
		if result.Outcome != want {
			t.Errorf("%s: outcome = %s, want %s (%+v)", scenario, result.Outcome, want, result)
		}
		if out.World.Task && scenario != "move_drive" {
			t.Errorf("%s: the navigation task was left running", scenario)
		}
		if scenario == "move_drive" && (out.World.Stopped != 27) {
			t.Errorf("the vehicle was not braked on arrival")
		}
	}
	result, _ := succeed[moveResult](t, "move_arrived")
	if result.Mode != "walk" || result.Distance > 1.5 || result.ElapsedMs < 5000 {
		t.Errorf("arrived: %+v", result)
	}
	if result, _ := succeed[moveResult](t, "move_stuck"); result.Distance < 25 || result.ElapsedMs > 7000 {
		t.Errorf("stuck: %+v", result)
	}
	out := fails(t, "move_cancel", "stopped")
	if out.World.Task || out.World.TasksCleared == 0 {
		t.Errorf("cancel left the task: %+v", out.World)
	}
	fails(t, "move_walk_in_vehicle", "failed")
}

func TestLuaSpawnAndCleanup(t *testing.T) {
	result, out := succeed[spawnResult](t, "spawn_ped")
	if !result.Confirmed || result.Entity.Type != "ped" || result.Entity.NetID == 0 || result.Entity.ModelName != "a_m_y_hipster_01" {
		t.Errorf("spawn: %+v", result)
	}
	if out.World.Requested != 1 || out.World.Released != 1 {
		t.Errorf("model requested %d, released %d", out.World.Requested, out.World.Released)
	}
	if out := fails(t, "spawn_unknown_model", "not_found"); out.World.Requested != 0 {
		t.Errorf("an unknown model was requested")
	}
	if out := fails(t, "spawn_model_never_loads", "timeout"); out.World.Requested != out.World.Released || out.World.Entities != 1 {
		t.Errorf("a model that never loaded leaked: %+v", out.World)
	}

	out, extra := run(t, "cleanup")
	var cleanup cleanupResult
	if err := json.Unmarshal(extra["cleanup"], &cleanup); err != nil || !cleanup.Confirmed || cleanup.Deleted != 2 {
		t.Errorf("cleanup = %s (%v)", extra["cleanup"], err)
	}
	if string(extra["foreignAlive"]) != "true" || !bytes.Contains(extra["deleteForeign"], []byte("not_allowed")) {
		t.Errorf("a foreign entity was touched: alive %s, delete %s", extra["foreignAlive"], extra["deleteForeign"])
	}
	// player, the foreign ped: the stop hook removed the last prop.
	if string(extra["beforeStop"]) != "3" || out.World.Entities != 2 || out.World.Records != 1 {
		t.Errorf("stop hook: before %s, after %d, records %d", extra["beforeStop"], out.World.Entities, out.World.Records)
	}
	if out.World.Requested != out.World.Released {
		t.Errorf("models leaked: %+v", out.World)
	}

	_, extra = run(t, "cleanup_stubborn")
	cleanup = cleanupResult{}
	if err := json.Unmarshal(extra["cleanup"], &cleanup); err != nil || cleanup.Confirmed || len(cleanup.Remaining) != 1 {
		t.Errorf("an undeletable entity must be reported: %s", extra["cleanup"])
	}

	_, extra = run(t, "spawn_limit")
	if string(extra["limit"]) != `"failed"` {
		t.Errorf("the entity limit did not stop spawning: %s", extra["limit"])
	}
}

func TestLuaVehicle(t *testing.T) {
	result, _ := succeed[vehicleResult](t, "vehicle_spawn")
	if !result.Confirmed || result.Vehicle == nil || result.Vehicle.Seat == nil || *result.Vehicle.Seat != -1 {
		t.Errorf("spawn: %+v", result)
	}
	result, _ = succeed[vehicleResult](t, "vehicle_enter_leave")
	if !result.Confirmed || result.Vehicle == nil || result.Vehicle.Plate != "LUGO 01" {
		t.Errorf("enter: %+v", result)
	}
	_, extra := run(t, "vehicle_enter_leave")
	if !bytes.Contains(extra["leave"], []byte(`"confirmed":true`)) {
		t.Errorf("leave: %s", extra["leave"])
	}
	fails(t, "vehicle_enter_none", "not_found")
	if result, out := succeed[vehicleResult](t, "vehicle_enter_timeout"); result.Confirmed || out.World.TasksCleared == 0 {
		t.Errorf("an enter that never happened was confirmed: %+v", result)
	}
	if result, _ := succeed[vehicleResult](t, "vehicle_repair"); !result.Confirmed || *result.Vehicle.EngineHealth != 1000 {
		t.Errorf("repair: %+v", result)
	}
}

func TestLuaPerception(t *testing.T) {
	state, _ := succeed[stateResult](t, "state")
	if state.ServerID != 7 || !state.Spawned || state.Health != 200 || state.Screen != "in" || state.Camera.Mode != "gameplay" || state.StateBag["job"] != "police" || !state.Weapon.Unarmed || state.Vehicle != nil {
		t.Errorf("state: %+v", state)
	}
	if state, _ = succeed[stateResult](t, "state_in_vehicle"); state.Vehicle == nil || *state.Vehicle.Seat != -1 || state.Vehicle.ModelName != "adder" {
		t.Errorf("state in vehicle: %+v", state.Vehicle)
	}

	entities, _ := succeed[entitiesResult](t, "entities")
	if entities.Count != 3 || len(entities.Entities) != 3 || entities.Entities[0].Type != "object" || entities.Entities[0].Distance != 1 || entities.Entities[2].StateBag["owner"] != "lugo" {
		t.Errorf("entities: %+v", entities)
	}
	if entities, _ = succeed[entitiesResult](t, "entities_model"); entities.Count != 1 || entities.Entities[0].ModelName != "adder" {
		t.Errorf("model filter: %+v", entities)
	}

	target, _ := succeed[lookAtResult](t, "look_at")
	if !target.Hit || target.Entity == nil || target.Entity.Type != "vehicle" || target.Distance != 25 || target.Position == nil {
		t.Errorf("look_at: %+v", target)
	}
	screen, _ := succeed[screenResult](t, "screen_to_screen")
	if screen.OnScreen == nil || !*screen.OnScreen || *screen.PixelX != 960 || screen.Width != 1920 {
		t.Errorf("screen: %+v", screen)
	}
	if screen, _ = succeed[screenResult](t, "screen_to_world"); screen.World == nil || screen.Direction == nil {
		t.Errorf("screen to world: %+v", screen)
	}
	prompts, _ := succeed[promptsResult](t, "prompts")
	if !prompts.HelpTextDisplayed || len(prompts.Blips) != 1 || len(prompts.Unavailable) != 4 {
		t.Errorf("prompts: %+v", prompts)
	}
}

func TestLuaPlayerActions(t *testing.T) {
	for scenario, want := range map[string]healthState{
		"health_heal":   {Health: 200},
		"health_revive": {Health: 200},
		"health_kill":   {Dead: true},
		"health_armour": {Health: 200, Armour: 60},
	} {
		result, _ := succeed[healthResult](t, scenario)
		if !result.Confirmed || result.After != want {
			t.Errorf("%s: %+v", scenario, result)
		}
	}
	interact, _ := succeed[interactResult](t, "interact")
	if interact.Control != 51 || interact.FramesApplied < 10 || interact.FramesSeenPressed != interact.FramesApplied {
		t.Errorf("interact: %+v", interact)
	}
	if interact, _ = succeed[interactResult](t, "interact_index"); interact.Control != 38 {
		t.Errorf("interact by index: %+v", interact)
	}
	fails(t, "interact_unknown", "invalid_argument")
	look, _ := succeed[lookResult](t, "look_heading")
	if !look.Confirmed || look.Heading != 270 || look.Camera == nil {
		t.Errorf("look: %+v", look)
	}
	if look, _ = succeed[lookResult](t, "look_coords"); !look.Confirmed || look.Heading != 0 {
		t.Errorf("look at coordinates: %+v", look)
	}
}

func TestLuaWorldSet(t *testing.T) {
	result, _ := succeed[setResult](t, "set_ok")
	if !result.Confirmed || result.Time.Hour != 21 || result.Weather.Next != "RAIN" || result.Note != "" {
		t.Errorf("set: %+v", result)
	}
	result, _ = succeed[setResult](t, "set_overridden")
	if result.Confirmed || result.Weather.Confirmed || result.Weather.Next != "CLEAR" || result.Note == "" {
		t.Errorf("an overridden change must be reported: %+v", result)
	}
	result, _ = succeed[setResult](t, "set_freeze_release")
	if !result.Confirmed || !result.Frozen {
		t.Errorf("freeze: %+v", result)
	}
	_, extra := run(t, "set_freeze_release")
	if !bytes.Contains(extra["release"], []byte(`"released":true`)) {
		t.Errorf("release: %s", extra["release"])
	}
}
