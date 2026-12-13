package quality

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

type network struct {
	env *live.Env
	now func() time.Time

	mu    sync.Mutex
	relay *Relay
}

func newNetwork(env *live.Env) *network {
	n := &network{env: env, now: time.Now}
	// An emergency stop must not strand the player behind a broken link: the
	// relay keeps forwarding, with normal conditions.
	env.Registry.OnStop(func() {
		if r := n.current(); r != nil {
			r.SetConditions(Conditions{}, Conditions{})
			r.Cut(0)
			n.log("network conditions restored after the stop")
		}
	})
	go func() {
		<-env.Context.Done()
		n.mu.Lock()
		r := n.relay
		n.relay = nil
		n.mu.Unlock()
		if r != nil {
			r.Close()
		}
	}()
	return n
}

func (n *network) current() *Relay {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.relay
}

func (n *network) log(text string) {
	n.env.Timeline.Append(live.Entry{Source: live.SourceAgent, Kind: live.KindNetwork, Text: text})
}

const conditionProperties = `"latencyMs":{"type":"integer","minimum":0,"maximum":10000,"description":"Added delay in each direction, ms."},
  "jitterMs":{"type":"integer","minimum":0,"maximum":10000,"description":"Random extra delay up to this value, ms. Packets stay in order unless reorderPercent is set."},
  "lossPercent":{"type":"number","minimum":0,"maximum":100,"description":"UDP packets dropped. Not applied to TCP, which would retransmit."},
  "duplicatePercent":{"type":"number","minimum":0,"maximum":100,"description":"UDP packets delivered twice."},
  "reorderPercent":{"type":"number","minimum":0,"maximum":100,"description":"UDP packets held back so that later ones overtake them."},
  "bandwidthKbps":{"type":"integer","minimum":0,"maximum":1000000,"description":"Rate limit in kilobits per second; 0 is unlimited, otherwise at least 8."}`

const directionProperties = `"up":{"type":"object","additionalProperties":false,"description":"Game to server. Replaces the shared values for this direction.","properties":{` + conditionProperties + `}},
  "down":{"type":"object","additionalProperties":false,"description":"Server to game. Replaces the shared values for this direction.","properties":{` + conditionProperties + `}}`

const clientProperty = `"client":{"type":"string","description":"Declared client whose computer runs the relay; the first one by default."}`

type conditionArgs struct {
	Client string `json:"client"`
	Conditions
	Up   *Conditions `json:"up"`
	Down *Conditions `json:"down"`
}

// resolve returns the conditions of both directions: the shared ones, unless a
// direction is given in full.
func (a conditionArgs) resolve() (up, down Conditions, err error) {
	up, down = a.Conditions, a.Conditions
	if a.Up != nil {
		up = *a.Up
	}
	if a.Down != nil {
		down = *a.Down
	}
	if err = up.validate(); err == nil {
		err = down.validate()
	}
	return
}

func (n *network) actions() []live.Action {
	return []live.Action{
		{
			Name:  "network.start",
			Local: true,
			Input: schema(clientProperty + `,
  "port":{"type":"integer","minimum":0,"maximum":65535,"description":"Loopback port, the same for UDP and TCP. Free port chosen when omitted."},
  ` + conditionProperties + `,
  ` + directionProperties),
			Run: n.start,
		},
		{
			Name:  "network.set",
			Local: true,
			Input: schema(clientProperty + `,
  ` + conditionProperties + `,
  ` + directionProperties),
			Run: n.set,
		},
		{
			Name:     "network.status",
			Local:    true,
			ReadOnly: true,
			Input:    schema(clientProperty),
			Run:      n.status,
		},
		{
			Name:  "network.cut",
			Local: true,
			Input: schema(clientProperty+`,
  "seconds":{"type":"integer","minimum":0,"maximum":300,"description":"Length of the interruption; 0 ends one early."}`, "seconds"),
			Run: n.cut,
		},
		{
			Name:  "network.stop",
			Local: true,
			Input: schema(clientProperty),
			Run:   n.stop,
		},
	}
}

func (n *network) start(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		conditionArgs
		Port int `json:"port"`
	}
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	up, down, err := args.resolve()
	if err != nil {
		return nil, err
	}
	if args.Port < 0 || args.Port > 65535 {
		return nil, live.Errorf(live.CodeInvalid, "port must be between 0 and 65535")
	}
	target := n.env.Config.Server.Address
	if target == "" {
		return nil, live.Errorf(live.CodeNotConfigured, "server.address is not set in the live configuration")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.relay != nil {
		return nil, live.Errorf(live.CodeInvalid, "a relay is already running on %s", n.relay.Address()).WithHint("Use network.set to change it or network.stop first.")
	}
	// The relay outlives the action: it ends with the MCP server, not with ctx.
	rnd := rand.New(rand.NewPCG(uint64(n.now().UnixNano()), 1))
	relay, err := StartRelay(n.env.Context, args.Port, target, up, down, rnd, n.now)
	if err != nil {
		return nil, err
	}
	n.relay = relay
	n.log(fmt.Sprintf("relay started on %s towards the configured server", relay.Address()))
	return map[string]any{
		"address": relay.Address(), "target": target, "up": up, "down": down,
		"next": "connect the game to address with game.connect; stopping the relay drops a game connected through it",
		"notes": []string{
			"after the HTTP handshake the game opens its ENet connection to the endpoint it was given: the relay address, unless the server sets sv_endpoints, in which case the game bypasses the relay and the conditions have no effect on gameplay",
			"the server sees the relay's loopback address instead of the player's",
			"loss, duplication and reordering apply to UDP only; TCP gets delay and bandwidth",
		},
	}, nil
}

func (n *network) require() (*Relay, error) {
	r := n.current()
	if r == nil {
		return nil, live.Errorf(live.CodeNotFound, "no relay is running").WithHint("Start one with network.start.")
	}
	return r, nil
}

func (n *network) set(_ context.Context, raw json.RawMessage) (any, error) {
	var args conditionArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	up, down, err := args.resolve()
	if err != nil {
		return nil, err
	}
	r, err := n.require()
	if err != nil {
		return nil, err
	}
	r.SetConditions(up, down)
	n.log("network conditions changed")
	return r.Status(), nil
}

func (n *network) status(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Client string `json:"client"`
	}
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	r := n.current()
	if r == nil {
		return map[string]any{"running": false}, nil
	}
	return map[string]any{"running": true, "relay": r.Status()}, nil
}

func (n *network) cut(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Client  string `json:"client"`
		Seconds *int   `json:"seconds"`
	}
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	if args.Seconds == nil || *args.Seconds < 0 || *args.Seconds > 300 {
		return nil, live.Errorf(live.CodeInvalid, "seconds must be between 0 and 300")
	}
	r, err := n.require()
	if err != nil {
		return nil, err
	}
	r.Cut(time.Duration(*args.Seconds) * time.Second)
	n.log(fmt.Sprintf("network cut for %d s", *args.Seconds))
	return map[string]any{"cutSeconds": *args.Seconds, "until": n.now().Add(time.Duration(*args.Seconds) * time.Second).UTC().Format(time.RFC3339), "note": "the cut runs in the background: the action returns at once"}, nil
}

func (n *network) stop(_ context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Client string `json:"client"`
	}
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	n.mu.Lock()
	r := n.relay
	n.relay = nil
	n.mu.Unlock()
	if r == nil {
		return nil, live.Errorf(live.CodeNotFound, "no relay is running")
	}
	final := r.Status()
	r.Close()
	n.log("relay stopped")
	return map[string]any{"stopped": true, "final": final, "note": "a game connected through the relay lost its connection; connect it to the real server address again"}, nil
}
