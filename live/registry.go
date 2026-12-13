package live

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"sync"
	"time"
)

// Action is one capability. It is exposed as an MCP tool and can be used as a
// scenario step, so features never register MCP tools themselves.
type Action struct {
	// Name is "<feature>.<verb>", for example "player.teleport". The MCP tool
	// is then "lugo_player_teleport" and its description is the localized
	// message "live.action.player.teleport".
	Name string
	// Input is the JSON Schema of the arguments, always of type object.
	Input json.RawMessage
	// ReadOnly actions change nothing and stay available after a stop.
	ReadOnly bool
	// Restart actions also count against limits.maxRestarts.
	Restart bool
	// Local actions run where the game runs (game.*, nui.*). They accept a
	// "client" argument and are forwarded to that client's remote agent.
	Local bool
	// Timeout overrides limits.actionTimeoutSec; negative means no deadline
	// other than the caller's.
	Timeout time.Duration
	Run     func(ctx context.Context, args json.RawMessage) (any, error)
}

var actionName = regexp.MustCompile(`^[a-z]+(\.[a-z]+(_[a-z]+)*)+$`)

// Registry runs every action through the same limits and timeline.
type Registry struct {
	mu       sync.Mutex
	actions  map[string]Action
	limits   LimitsConfig
	timeline *Timeline
	started  time.Time
	count    int
	restarts int
	stopped  string
	stop     chan struct{}
	onStop   []func()
	// forward runs a Local action on another computer. See SetForwarder.
	forward func(ctx context.Context, action string, args json.RawMessage) (result any, handled bool, err error)
}

// NewRegistry returns an empty registry.
func NewRegistry(limits LimitsConfig, timeline *Timeline) *Registry {
	return &Registry{actions: map[string]Action{}, limits: limits, timeline: timeline, started: time.Now(), stop: make(chan struct{})}
}

// Add registers actions. It panics on a programming error.
func (r *Registry) Add(actions ...Action) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, action := range actions {
		var input struct {
			Type string `json:"type"`
		}
		if !actionName.MatchString(action.Name) || action.Run == nil {
			panic(fmt.Sprintf("live: invalid action %q", action.Name))
		}
		if err := json.Unmarshal(action.Input, &input); err != nil || input.Type != "object" {
			panic(fmt.Sprintf("live: action %s needs an object input schema", action.Name))
		}
		if _, exists := r.actions[action.Name]; exists {
			panic(fmt.Sprintf("live: duplicate action %s", action.Name))
		}
		r.actions[action.Name] = action
	}
}

// Actions lists the actions by name.
func (r *Registry) Actions() []Action {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := make([]Action, 0, len(r.actions))
	for _, action := range r.actions {
		list = append(list, action)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

// SetForwarder installs the function that runs Local actions on the computer of
// a client with a remote agent. It returns handled=false for local clients.
func (r *Registry) SetForwarder(forward func(context.Context, string, json.RawMessage) (any, bool, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.forward = forward
}

// OnStop registers a hook called once per emergency stop, for example to
// release pressed keys. Hooks must be quick and must not call the registry.
func (r *Registry) OnStop(hook func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onStop = append(r.onStop, hook)
}

// Stop cancels running actions and refuses new ones that change anything, until
// Resume. Only the user resumes: it is not exposed as an action.
func (r *Registry) Stop(reason string) {
	r.mu.Lock()
	if r.stopped != "" {
		r.mu.Unlock()
		return
	}
	if reason == "" {
		reason = "stopped by the user"
	}
	r.stopped = reason
	close(r.stop)
	hooks := append([]func(){}, r.onStop...)
	r.mu.Unlock()
	for _, hook := range hooks {
		hook()
	}
	r.timeline.Append(Entry{Source: SourceAgent, Kind: KindInterrupt, Text: reason})
}

// Resume accepts actions again and starts a new task budget.
func (r *Registry) Resume() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped == "" {
		return
	}
	r.stopped, r.stop = "", make(chan struct{})
	r.started, r.count, r.restarts = time.Now(), 0, 0
}

// Usage describes the current task budget.
type Usage struct {
	Actions     int    `json:"actions"`
	MaxActions  int    `json:"maxActions"`
	Restarts    int    `json:"restarts"`
	MaxRestarts int    `json:"maxRestarts"`
	Minutes     int    `json:"minutes"`
	MaxMinutes  int    `json:"maxMinutes"`
	Stopped     string `json:"stopped,omitempty"`
}

// Usage returns the current task budget.
func (r *Registry) Usage() Usage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Usage{r.count, r.limits.MaxActions, r.restarts, r.limits.MaxRestarts, int(time.Since(r.started).Minutes()), r.limits.MaxMinutes, r.stopped}
}

func (r *Registry) admit(name string) (Action, chan struct{}, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	action, ok := r.actions[name]
	if !ok {
		return action, nil, Errorf(CodeNotFound, "unknown action %q", name)
	}
	if action.ReadOnly {
		// A stop also ends waits that are running, but reading stays possible
		// afterwards so that the agent can report.
		if r.stopped != "" {
			return action, nil, nil
		}
		return action, r.stop, nil
	}
	const hint = "Stop acting and report to the user, who decides whether to start a new task."
	switch {
	case r.stopped != "":
		return action, nil, Errorf(CodeStopped, "live control is stopped: %s", r.stopped).WithHint(hint)
	case r.count >= r.limits.MaxActions:
		return action, nil, Errorf(CodeStopped, "the task reached its limit of %d actions", r.limits.MaxActions).WithHint(hint)
	case time.Since(r.started) >= time.Duration(r.limits.MaxMinutes)*time.Minute:
		return action, nil, Errorf(CodeStopped, "the task reached its limit of %d minutes", r.limits.MaxMinutes).WithHint(hint)
	case action.Restart && r.restarts >= r.limits.MaxRestarts:
		return action, nil, Errorf(CodeStopped, "the task reached its limit of %d restarts", r.limits.MaxRestarts).WithHint(hint)
	}
	r.count++
	if action.Restart {
		r.restarts++
	}
	return action, r.stop, nil
}

// Call runs an action. Scenario steps and MCP tools both use it. Failures are
// returned as *Error.
func (r *Registry) Call(ctx context.Context, name string, args json.RawMessage) (result any, err error) {
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	action, stop, err := r.admit(name)
	if err != nil {
		return nil, err
	}
	timeout := action.Timeout
	if timeout == 0 {
		timeout = r.limits.ActionTimeout()
	}
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	defer cancel()
	if stop != nil {
		go func() {
			select {
			case <-stop:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	started := time.Now()
	defer func() {
		if recovered := recover(); recovered != nil {
			result, err = nil, Errorf(CodeFailed, "action %s panicked", name)
		}
		if err != nil {
			err = AsError(err)
		}
		if action.ReadOnly {
			return
		}
		// Arguments may hold credentials or player data: record the outcome only.
		record := map[string]any{"durationMs": time.Since(started).Milliseconds(), "ok": err == nil}
		if err != nil {
			record["error"] = err.Error()
		}
		data, _ := json.Marshal(record)
		r.timeline.Append(Entry{Source: SourceAgent, Kind: KindAction, Name: name, Data: data})
	}()
	if action.Local {
		r.mu.Lock()
		forward := r.forward
		r.mu.Unlock()
		if forward != nil {
			if result, handled, err := forward(ctx, name, args); handled {
				return result, err
			}
		}
	}
	return action.Run(ctx, args)
}

// Decode strictly decodes action arguments and reports a usable error.
func Decode(args json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytesReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return Errorf(CodeInvalid, "invalid arguments: %v", err)
	}
	return nil
}
