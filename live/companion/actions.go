package companion

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

// Register adds the companion actions and starts the event reader. It never
// fails because the server is offline.
func Register(env *live.Env) error {
	c, ok := env.Companion.(*Client)
	if !ok {
		c = New(env)
		env.Companion = c
	}
	s := &service{env: env, c: c}
	env.Registry.Add(s.actions()...)
	go (&poller{c: c}).run(env.Context)
	return nil
}

type service struct {
	env *live.Env
	c   *Client
}

func schema(properties string, required ...string) json.RawMessage {
	req := ""
	if len(required) > 0 {
		req = `,"required":["` + strings.Join(required, `","`) + `"]`
	}
	return json.RawMessage(`{"type":"object","properties":{` + properties + `}` + req + `,"additionalProperties":false}`)
}

const (
	clientProp  = `"client":{"type":"string","description":"Declared client name; defaults to the first declared client."}`
	nameProp    = `"name":{"type":"string","description":"Resource name, for example garage."}`
	timeoutProp = `"timeoutMs":{"type":"integer","minimum":100,"maximum":120000,"description":"Wait at most this long. Defaults to 10000."}`
)

func (s *service) actions() []live.Action {
	return []live.Action{
		{Name: "companion.install", Input: schema(`"dir":{"type":"string","description":"Workspace-relative resources directory that receives lugo_companion, for example resources/[local]."},"overwrite":{"type":"boolean","description":"Replace files that differ from this Lugo version. Default false: they are only reported."}`, "dir"), Run: s.install},
		{Name: "companion.status", Input: schema(``), ReadOnly: true, Run: s.status},
		{Name: "resource.list", Input: schema(`"state":{"type":"string","description":"Only resources in this state, such as started or stopped."},"contains":{"type":"string","description":"Only names containing this text."},"limit":{"type":"integer","minimum":1,"maximum":500},"offset":{"type":"integer","minimum":0}`), ReadOnly: true, Timeout: 20 * time.Second, Run: s.forward("resource.list")},
		{Name: "resource.refresh", Input: schema(``), Run: s.forward("resource.refresh")},
		{Name: "resource.ensure", Input: schema(nameProp, "name"), Restart: true, Run: s.resourceOp("ensure")},
		{Name: "resource.start", Input: schema(nameProp, "name"), Run: s.resourceOp("start")},
		{Name: "resource.stop", Input: schema(nameProp, "name"), Run: s.resourceOp("stop")},
		{Name: "resource.restart", Input: schema(nameProp, "name"), Restart: true, Run: s.resourceOp("restart")},
		{Name: "event.trigger", Input: schema(`"direction":{"type":"string","enum":["server","client","server_to_client","client_to_server"],"description":"server and client raise a local event on that side. server_to_client is TriggerClientEvent to the client; client_to_server is raised by the client, so source is the real player."},"name":{"type":"string"},"args":{"type":"array","items":{},"description":"JSON arguments, nulls included."},`+clientProp+`,"waitFor":{"type":"string","description":"Name of a reply event to wait for after triggering."},"replySide":{"type":"string","enum":["server","client"],"description":"Where the reply is observed. Defaults to the side opposite the target of the trigger."},`+timeoutProp, "direction", "name"), Timeout: 130 * time.Second, Run: s.trigger},
		{Name: "event.listen", Input: schema(`"names":{"type":"array","items":{"type":"string"},"description":"Event names to record."},"resource":{"type":"string","description":"Also listen to every event the workspace index declares in this resource."},"side":{"type":"string","enum":["server","client","both"],"description":"Defaults to both."},` + clientProp + `,"ttlSec":{"type":"integer","minimum":1,"maximum":3600,"description":"How long to listen. Defaults to 600."}`), Run: s.listen},
		{Name: "event.trace_status", Input: schema(clientProp), ReadOnly: true, Run: s.traceStatus},
		{Name: "export.call", Input: schema(`"resource":{"type":"string"},"export":{"type":"string"},"args":{"type":"array","items":{}},"side":{"type":"string","enum":["server","client"],"description":"Defaults to server."},`+clientProp+`,`+timeoutProp, "resource", "export"), Run: s.exportCall},
		{Name: "command.run", Input: schema(`"command":{"type":"string","description":"One command line for the game console of the client."},`+clientProp, "command"), Run: s.commandRun},
	}
}

func (s *service) forward(method string) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, args json.RawMessage) (any, error) {
		var params map[string]any
		if err := live.Decode(args, &params); err != nil {
			return nil, err
		}
		var out any
		if err := s.c.Server(ctx, method, params, &out); err != nil {
			return nil, err
		}
		return out, nil
	}
}

type nameArgs struct {
	Name string `json:"name"`
}

func (s *service) resourceOp(verb string) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, args json.RawMessage) (any, error) {
		var a nameArgs
		if err := live.Decode(args, &a); err != nil {
			return nil, err
		}
		self := a.Name == resourceName
		if self && verb == "stop" {
			return nil, live.Errorf(live.CodeNotAllowed, "%s carries the live connection and cannot be stopped", resourceName)
		}
		var before struct {
			Boot string `json:"boot"`
		}
		if self {
			_ = s.c.Server(ctx, "companion.status", nil, &before)
		}
		var out map[string]any
		if err := s.c.Server(ctx, "resource."+verb, a, &out); err != nil {
			return nil, err
		}
		if self {
			return s.awaitRestart(ctx, before.Boot, out)
		}
		return out, nil
	}
}

// awaitRestart confirms that the companion came back with a new boot id.
func (s *service) awaitRestart(ctx context.Context, previous string, out map[string]any) (any, error) {
	for {
		if !sleep(ctx, 500*time.Millisecond) {
			return nil, ctx.Err()
		}
		var status struct {
			Boot string `json:"boot"`
		}
		callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := s.c.Server(callCtx, "companion.status", nil, &status)
		cancel()
		if err == nil && status.Boot != "" && status.Boot != previous {
			out["state"], out["confirmed"], out["restarting"], out["boot"] = "started", true, false, status.Boot
			return out, nil
		}
	}
}

func (s *service) status(ctx context.Context, _ json.RawMessage) (any, error) {
	var out map[string]any
	if err := s.c.Server(ctx, "companion.status", nil, &out); err != nil {
		e := live.AsError(err)
		if e.Code == live.CodeStopped || e.Code == live.CodeTimeout && ctx.Err() != nil {
			return nil, err
		}
		return map[string]any{"reachable": false, "error": e}, nil
	}
	out["reachable"] = true
	if embedded := embeddedVersion(); embedded != "" {
		out["embeddedVersion"] = embedded
		out["outdated"] = out["version"] != embedded
	}
	if clients, ok := out["clients"].([]any); ok && s.env.Config != nil {
		named := make([]map[string]any, 0, len(clients))
		for _, item := range clients {
			entry, _ := item.(map[string]any)
			for _, declared := range s.env.Config.Clients {
				if entry["identifier"] == declared.Identifier {
					named = append(named, map[string]any{"name": declared.Name, "connected": entry["connected"]})
				}
			}
		}
		out["clients"] = named
	}
	return out, nil
}

// target resolves where a trigger runs: the lua method side and the identifier.
type triggerArgs struct {
	Direction string `json:"direction"`
	Name      string `json:"name"`
	Args      []any  `json:"args"`
	Client    string `json:"client"`
	WaitFor   string `json:"waitFor"`
	ReplySide string `json:"replySide"`
	TimeoutMs int    `json:"timeoutMs"`
}

func (s *service) trigger(ctx context.Context, raw json.RawMessage) (any, error) {
	var a triggerArgs
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	if a.Args == nil {
		a.Args = []any{}
	}
	replySide := a.ReplySide
	if replySide == "" {
		replySide = map[string]string{"server": "server", "client": "client", "server_to_client": "server", "client_to_server": "client"}[a.Direction]
	}
	if replySide == "" {
		return nil, live.Errorf(live.CodeInvalid, "unknown direction %q", a.Direction)
	}
	wait := time.Duration(a.TimeoutMs) * time.Millisecond
	if wait <= 0 {
		wait = 5 * time.Second
	}
	wait = min(wait, 60*time.Second)
	if a.WaitFor != "" {
		if err := s.listenOn(ctx, replySide, a.Client, []string{a.WaitFor}, int(wait/time.Second)+10, nil); err != nil {
			return nil, err
		}
	}
	// The cursor is taken before triggering: a fast reply must not be missed.
	cursor := s.env.Timeline.Cursor()
	params := map[string]any{"direction": a.Direction, "name": a.Name, "args": a.Args}
	var result map[string]any
	var err error
	switch a.Direction {
	case "server":
		err = s.c.Server(ctx, "event.trigger", params, &result)
	case "server_to_client":
		identifier, ierr := s.c.identifier(a.Client)
		if ierr != nil {
			return nil, ierr
		}
		params["identifier"] = identifier
		err = s.c.Server(ctx, "event.trigger", params, &result)
	default:
		err = s.c.Client(ctx, a.Client, "event.trigger", params, &result)
	}
	if err != nil {
		return nil, err
	}
	if a.WaitFor == "" {
		return result, nil
	}
	clientName := ""
	if replySide == "client" {
		client, cerr := s.env.Config.Client(a.Client)
		if cerr != nil {
			return nil, cerr
		}
		clientName = client.Name
	}
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	entry, err := s.env.Timeline.Wait(waitCtx, cursor, func(e live.Entry) bool {
		return e.Kind == live.KindEvent && e.Name == a.WaitFor && e.Source == replySide && (clientName == "" || e.Client == clientName)
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, live.Errorf(live.CodeTimeout, "%s was triggered but %s was not seen on the %s within %s", a.Name, a.WaitFor, replySide, wait)
	}
	result["reply"] = map[string]any{"name": entry.Name, "source": entry.Source, "client": entry.Client, "data": entry.Data}
	result["replied"] = true
	return result, nil
}

// listenOn asks one side to record events. into receives the Lua answer.
func (s *service) listenOn(ctx context.Context, side, client string, names []string, ttlSec int, into any) error {
	params := map[string]any{"names": names, "ttlSec": ttlSec}
	if side == "client" {
		return s.c.Client(ctx, client, "event.listen", params, into)
	}
	return s.c.Server(ctx, "event.listen", params, into)
}

type listenArgs struct {
	Names    []string `json:"names"`
	Resource string   `json:"resource"`
	Side     string   `json:"side"`
	Client   string   `json:"client"`
	TTLSec   int      `json:"ttlSec"`
}

func (s *service) listen(ctx context.Context, raw json.RawMessage) (any, error) {
	var a listenArgs
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	names := slices.Clone(a.Names)
	if a.Resource != "" && s.env.Workspace != nil {
		for _, symbol := range s.env.Workspace.Symbols() {
			if symbol.Resource == a.Resource && strings.Contains(strings.ToLower(symbol.Kind), "event") && !slices.Contains(names, symbol.Name) {
				names = append(names, symbol.Name)
			}
		}
	}
	if len(names) == 0 {
		return nil, live.Errorf(live.CodeInvalid, "names is empty and no event of resource %q is indexed", a.Resource)
	}
	if len(names) > 64 {
		return nil, live.Errorf(live.CodeInvalid, "at most 64 events can be listened to at once, got %d", len(names))
	}
	ttl := a.TTLSec
	if ttl == 0 {
		ttl = 600
	}
	sides := []string{"server", "client"}
	if a.Side == "server" || a.Side == "client" {
		sides = []string{a.Side}
	}
	result := map[string]any{"names": names}
	failures := 0
	for _, side := range sides {
		var out any
		if err := s.listenOn(ctx, side, a.Client, names, ttl, &out); err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			result[side] = map[string]any{"listening": false, "error": live.AsError(err)}
			failures++
			continue
		}
		result[side] = map[string]any{"listening": true, "status": out}
	}
	if failures == len(sides) {
		return nil, live.Errorf(live.CodeUnavailable, "no side could start listening: %v", result[sides[0]])
	}
	return result, nil
}

func (s *service) traceStatus(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		Client string `json:"client"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	var server, client any
	if err := s.c.Server(ctx, "event.trace_status", nil, &server); err != nil {
		return nil, err
	}
	result := map[string]any{"server": server}
	if err := s.c.Client(ctx, a.Client, "event.trace_status", nil, &client); err != nil {
		result["clientError"] = live.AsError(err)
	} else {
		result["client"] = client
	}
	return result, nil
}

type exportArgs struct {
	Resource  string `json:"resource"`
	Export    string `json:"export"`
	Args      []any  `json:"args"`
	Side      string `json:"side"`
	Client    string `json:"client"`
	TimeoutMs int    `json:"timeoutMs"`
}

func (s *service) exportCall(ctx context.Context, raw json.RawMessage) (any, error) {
	var a exportArgs
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	if a.Args == nil {
		a.Args = []any{}
	}
	if a.TimeoutMs > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(a.TimeoutMs)*time.Millisecond)
		defer cancel()
	}
	params := map[string]any{"resource": a.Resource, "export": a.Export, "args": a.Args}
	var out any
	var err error
	switch a.Side {
	case "", "server":
		err = s.c.Server(ctx, "export.call", params, &out)
	case "client":
		err = s.c.Client(ctx, a.Client, "export.call", params, &out)
	default:
		return nil, live.Errorf(live.CodeInvalid, "side must be server or client")
	}
	return out, err
}

func (s *service) commandRun(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		Command string `json:"command"`
		Client  string `json:"client"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	var out map[string]any
	if err := s.c.Client(ctx, a.Client, "command.run", map[string]any{"command": a.Command}, &out); err != nil {
		return nil, err
	}
	out["confirmed"] = false
	out["note"] = "The command line was submitted to the game console; its effect is not observed here. Read the timeline for its output."
	return out, nil
}
