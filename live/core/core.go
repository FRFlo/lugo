// Package core holds the actions that are about live control itself: what is
// configured and reachable, the emergency stop, and the single timeline.
package core

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	defaultLimit   = 100
	maxLimit       = 500
	maxTimelineOut = 256 << 10
)

// probeTimeout is a variable so that tests stay fast.
var probeTimeout = 3 * time.Second

// Register adds live.status, live.stop and live.timeline. All three are
// read-only for the registry so that limits and a stop never block them.
func Register(env *live.Env) error {
	env.Registry.Add(
		live.Action{Name: "live.status", Input: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{}}`), ReadOnly: true,
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return status(ctx, env), nil }},
		live.Action{Name: "live.stop", ReadOnly: true, Input: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"reason":{"type":"string","maxLength":200,"description":"Why live control is stopped, recorded in the timeline."}}}`),
			Run: func(_ context.Context, args json.RawMessage) (any, error) { return stop(env, args) }},
		live.Action{Name: "live.timeline", ReadOnly: true, Input: timelineSchema,
			Run: func(_ context.Context, args json.RawMessage) (any, error) { return timeline(env, args) }},
	)
	return nil
}

// Probe is the outcome of one quick reachability check.
type Probe struct {
	Name      string `json:"name"`
	Action    string `json:"action"`
	Client    string `json:"client,omitempty"`
	OK        bool   `json:"ok"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
	ElapsedMs int64  `json:"elapsedMs"`
}

// ClientStatus names a declared client. Identifiers are never reported.
type ClientStatus struct {
	Name   string `json:"name"`
	Remote bool   `json:"remote"`
}

// Status is the result of live.status.
type Status struct {
	Server    ServerStatus   `json:"server"`
	Companion bool           `json:"companionConfigured"`
	Clients   []ClientStatus `json:"clients"`
	Probes    []Probe        `json:"probes"`
	Actions   int            `json:"actions"`
	Usage     live.Usage     `json:"usage"`
}

// ServerStatus is the configured part of the server.
type ServerStatus struct {
	Provider string `json:"provider,omitempty"`
	Address  string `json:"address,omitempty"`
}

func status(ctx context.Context, env *live.Env) Status {
	config := env.Config
	actions := env.Registry.Actions()
	registered := map[string]bool{}
	for _, action := range actions {
		registered[action.Name] = action.ReadOnly
	}
	result := Status{
		Server:    ServerStatus{Provider: config.Server.Provider, Address: config.Server.Address},
		Companion: config.Companion.URL != "",
		Clients:   []ClientStatus{},
		Actions:   len(actions),
		Usage:     env.Registry.Usage(),
	}
	type probe struct{ name, action, client string }
	var probes []probe
	for _, p := range []probe{{"server", "server.status", ""}, {"companion", "companion.status", ""}} {
		probes = append(probes, p)
	}
	for _, client := range config.Clients {
		result.Clients = append(result.Clients, ClientStatus{Name: client.Name, Remote: client.Agent != nil})
		probes = append(probes, probe{"game", "game.status", client.Name}, probe{"nui", "nui.resources", client.Name})
	}
	// Only read-only actions are probed: a status call must never act.
	probes = slices.DeleteFunc(probes, func(p probe) bool { readOnly, ok := registered[p.action]; return !ok || !readOnly })
	result.Probes = make([]Probe, len(probes))
	var wg sync.WaitGroup
	for i, p := range probes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()
			args := json.RawMessage(`{}`)
			if p.client != "" {
				args, _ = json.Marshal(map[string]string{"client": p.client})
			}
			started := time.Now()
			answer, err := env.Registry.Call(ctx, p.action, args)
			if err == nil {
				err = down(answer)
			}
			out := Probe{Name: p.name, Action: p.action, Client: p.client, OK: err == nil, ElapsedMs: time.Since(started).Milliseconds()}
			if err != nil {
				e := live.AsError(err)
				out.Code, out.Message = e.Code, e.Message
			}
			result.Probes[i] = out
		}()
	}
	wg.Wait()
	return result
}

// down reads the answer of a status action. Such an action succeeds in
// reporting that its target is down, which is not a working target.
func down(answer any) error {
	data, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	var state struct {
		Reachable *bool       `json:"reachable"`
		Running   *bool       `json:"running"`
		Error     *live.Error `json:"error"`
	}
	_ = json.Unmarshal(data, &state) // an answer of another shape states nothing
	switch {
	case state.Reachable != nil && !*state.Reachable:
		if state.Error != nil {
			return state.Error
		}
		return live.Errorf(live.CodeUnavailable, "it does not answer")
	case state.Running != nil && !*state.Running:
		return live.Errorf(live.CodeUnavailable, "it is not running")
	}
	return nil
}

func stop(env *live.Env, args json.RawMessage) (any, error) {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := live.Decode(args, &in); err != nil {
		return nil, err
	}
	// Stop is idempotent, so a repeated call keeps the first reason.
	env.Registry.Stop(in.Reason)
	usage := env.Registry.Usage()
	return map[string]any{"stopped": usage.Stopped != "", "reason": usage.Stopped}, nil
}

var timelineSchema = json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
"source":{"type":"string","enum":["server","client","nui","agent"]},
"kind":{"type":"string","description":"For example log, error, event, state, sql, action, network, interrupt."},
"client":{"type":"string","description":"Declared client name."},
"resource":{"type":"string"},
"name":{"type":"string","description":"Exact entry name, such as an event name."},
"contains":{"type":"string","description":"Substring of the entry text."},
"pattern":{"type":"string","description":"RE2 regular expression applied to the entry text."},
"cursor":{"type":"integer","minimum":0,"description":"Return entries after this sequence number. Use the returned next value to continue."},
"limit":{"type":"integer","minimum":1,"maximum":500,"description":"Maximum entries, default 100."},
"tail":{"type":"integer","minimum":1,"maximum":500,"description":"Return the most recent N matching entries instead of reading from cursor."}}}`)

type timelineArgs struct {
	live.Match
	Cursor uint64 `json:"cursor"`
	Limit  int    `json:"limit"`
	Tail   int    `json:"tail"`
}

// Page is the result of live.timeline.
type Page struct {
	Entries   []live.Entry `json:"entries"`
	Next      uint64       `json:"next"`
	Dropped   bool         `json:"dropped,omitempty"`
	Truncated bool         `json:"truncated,omitempty"`
}

func timeline(env *live.Env, args json.RawMessage) (any, error) {
	var in timelineArgs
	if err := live.Decode(args, &in); err != nil {
		return nil, err
	}
	match, err := in.Compile()
	if err != nil {
		return nil, err
	}
	if in.Limit <= 0 {
		in.Limit = defaultLimit
	}
	in.Limit = min(in.Limit, maxLimit)
	page := Page{Entries: []live.Entry{}}
	if in.Tail > 0 {
		found, next, dropped := env.Timeline.Since(0, match, 0)
		found = found[max(0, len(found)-min(in.Tail, maxLimit)):]
		// Keep the newest entries when the page is too large.
		keep, size := len(found), 0
		for keep > 0 && size+entrySize(found[keep-1]) <= maxTimelineOut {
			keep--
			size += entrySize(found[keep])
		}
		page.Truncated = keep > 0
		page.Entries, page.Next, page.Dropped = append(page.Entries, found[keep:]...), next, dropped
		return page, nil
	}
	found, next, dropped := env.Timeline.Since(in.Cursor, match, in.Limit)
	page.Entries, page.Next, page.Dropped = append(page.Entries, found...), next, dropped
	size := 0
	for i, entry := range found {
		size += entrySize(entry)
		if size > maxTimelineOut && i > 0 {
			// Continue from the last entry that was returned.
			page.Entries, page.Next, page.Truncated = page.Entries[:i], found[i-1].Seq, true
			break
		}
	}
	return page, nil
}

func entrySize(e live.Entry) int { return len(e.Text) + len(e.Data) + 200 }
