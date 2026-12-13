// Package player controls the tested player and perceives the world around it.
//
// Everything runs in the game client through the lugo_companion resource. This
// package validates arguments, sets deadlines that exceed the Lua side's own
// timeouts, and types the answers. Only routing buckets need the server.
package player

import (
	"context"
	"encoding/json"
	"time"

	"github.com/FRFlo/lugo/live"
)

// Deadlines of the Go side. Each is the longest Lua timeout of the action plus
// room for the work around its waits. The companion client stops a call after
// 120 seconds whatever is asked, so none may exceed that.
const (
	shortTimeout = 30 * time.Second
	longTimeout  = 90 * time.Second
	moveTimeout  = 110 * time.Second
)

// request is implemented by every argument struct through Base.
type request interface {
	target() *string
	validate() error
}

// Base carries the declared client every client action accepts.
type Base struct {
	Client string `json:"client,omitempty"`
}

func (b *Base) target() *string { return &b.Client }

// Register adds the player.* and world.* actions.
func Register(env *live.Env) error {
	env.Registry.Add(
		clientAction[stateResult, stateArgs](env, "player.state", true, shortTimeout, stateSchema),
		clientAction[teleportResult, teleportArgs](env, "player.teleport", false, longTimeout, teleportSchema),
		clientAction[moveResult, moveArgs](env, "player.move", false, moveTimeout, moveSchema),
		clientAction[lookResult, lookArgs](env, "player.look", false, shortTimeout, lookSchema),
		clientAction[vehicleResult, vehicleArgs](env, "player.vehicle", false, longTimeout, vehicleSchema),
		clientAction[interactResult, interactArgs](env, "player.interact", false, shortTimeout, interactSchema),
		clientAction[healthResult, healthArgs](env, "player.health", false, shortTimeout, healthSchema),
		bucketAction(env),
		clientAction[entitiesResult, entitiesArgs](env, "world.entities", true, shortTimeout, entitiesSchema),
		clientAction[lookAtResult, lookAtArgs](env, "world.look_at", true, shortTimeout, lookAtSchema),
		clientAction[screenResult, screenArgs](env, "world.screen", true, shortTimeout, screenSchema),
		clientAction[promptsResult, promptsArgs](env, "world.prompts", true, shortTimeout, promptsSchema),
		clientAction[spawnResult, spawnArgs](env, "world.spawn_ped", false, longTimeout, spawnSchema),
		clientAction[cleanupResult, cleanupArgs](env, "world.cleanup", false, shortTimeout, cleanupSchema),
		clientAction[setResult, setArgs](env, "world.set", false, shortTimeout, setSchema),
	)
	return nil
}

// clientAction decodes and validates the arguments, calls the Lua method named
// like the action on the declared client and types the answer. P is inferred.
func clientAction[R any, A any, P interface {
	*A
	request
}](env *live.Env, name string, readOnly bool, timeout time.Duration, schema string) live.Action {
	return live.Action{
		Name:     name,
		Input:    json.RawMessage(schema),
		ReadOnly: readOnly,
		Timeout:  timeout,
		Run: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var args A
			request := P(&args)
			if err := live.Decode(raw, &args); err != nil {
				return nil, err
			}
			if err := request.validate(); err != nil {
				return nil, err
			}
			client, err := env.Config.Client(*request.target())
			if err != nil {
				return nil, err
			}
			*request.target() = "" // the client is chosen by the call, not by Lua
			var result R
			if err := env.Companion.Client(ctx, client.Name, name, &args, &result); err != nil {
				return nil, err
			}
			if !readOnly {
				record(env, client.Name, name, result)
			}
			return &result, nil
		},
	}
}

// record adds the observed outcome to the timeline, attributed to the client.
func record(env *live.Env, client, action string, result any) {
	data, err := json.Marshal(result)
	if err != nil {
		return
	}
	env.Timeline.Append(live.Entry{Source: live.SourceClient, Kind: live.KindState, Client: client, Name: action, Text: action, Data: data})
}
