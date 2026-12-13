// Package features is the composition root of live control: it builds the
// environment and registers every feature. It is the only package that knows
// all of them.
package features

import (
	"context"
	"fmt"
	"strings"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/agent"
	"github.com/FRFlo/lugo/live/companion"
	"github.com/FRFlo/lugo/live/core"
	"github.com/FRFlo/lugo/live/eval"
	"github.com/FRFlo/lugo/live/fixture"
	"github.com/FRFlo/lugo/live/game"
	"github.com/FRFlo/lugo/live/nui"
	"github.com/FRFlo/lugo/live/player"
	"github.com/FRFlo/lugo/live/quality"
	"github.com/FRFlo/lugo/live/scenario"
	"github.com/FRFlo/lugo/live/server"
)

type named struct {
	name     string
	register live.Feature
}

// mainFeatures is the list of features of the main computer, in registration
// order. Add a new feature here, one line.
var mainFeatures = []named{
	{"core", core.Register},
	{"server", server.Register},
	{"companion", companion.Register},
	{"player", player.Register},
	{"fixture", fixture.Register},
	{"game", game.Register},
	{"nui", nui.Register},
	{"scenario", scenario.Register},
	{"quality", quality.Register},
	{"eval", eval.Register},
}

// Start builds the environment of the main computer and registers every
// feature. Nothing connects yet: the server and the game may start later.
func Start(ctx context.Context, config *live.Config, workspace live.Workspace) (*live.Env, error) {
	env := newEnv(ctx, config, workspace)
	// The companion client comes first: the other features reach the server
	// through it while they register.
	env.Companion = companion.New(env)
	err := register(env, mainFeatures...)
	if err != nil {
		return nil, err
	}
	agent.Install(env)
	return env, nil
}

// StartAgent builds the environment of a second computer, which serves only
// the actions that run where the game runs.
func StartAgent(ctx context.Context, config *live.Config) (*live.Env, error) {
	env := newEnv(ctx, config, noWorkspace{})
	env.Companion = noCompanion{}
	if err := register(env, named{"game", game.Register}, named{"nui", nui.Register}, named{"quality", quality.Register}); err != nil {
		return nil, err
	}
	return env, nil
}

// ToolName is the MCP tool of an action: "player.teleport" is
// "lugo_player_teleport".
func ToolName(action string) string {
	return "lugo_" + strings.ReplaceAll(action, ".", "_")
}

func newEnv(ctx context.Context, config *live.Config, workspace live.Workspace) *live.Env {
	timeline := live.NewTimeline()
	return &live.Env{Config: config, Registry: live.NewRegistry(config.Limits, timeline), Timeline: timeline, Workspace: workspace, Context: ctx}
}

func register(env *live.Env, features ...named) (err error) {
	var current string
	// The registry panics on a malformed action. That must disable live control,
	// not the whole MCP server.
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("live %s: %v", current, recovered)
		}
	}()
	for _, feature := range features {
		current = feature.name
		if err := feature.register(env); err != nil {
			return fmt.Errorf("live %s: %w", feature.name, err)
		}
	}
	return nil
}

type noWorkspace struct{}

func (noWorkspace) Root() string               { return "" }
func (noWorkspace) Resources() []live.Resource { return nil }
func (noWorkspace) Symbols() []live.Symbol     { return nil }
func (noWorkspace) ResourceOf(string) string   { return "" }
func (noWorkspace) Resolve(string) string      { return "" }

// noCompanion keeps the agent computer from reaching the server: the token
// and the decisions about the server stay on the main computer.
type noCompanion struct{}

func (noCompanion) Server(context.Context, string, any, any) error { return errNoCompanion }

func (noCompanion) Client(context.Context, string, string, any, any) error { return errNoCompanion }

var errNoCompanion = live.Errorf(live.CodeUnavailable, "the companion is only reachable from the main computer")
