package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	defaultStartTimeout = 120
	defaultStopTimeout  = 60
	maxCommandLength    = 4096
	maxWindow           = 10 * time.Second
	logsLimit           = 100
)

var (
	timeoutSchema = `"timeoutSec":{"type":"integer","minimum":1,"maximum":600,"description":"How long to wait for the server to answer, in seconds."}`
	settleQuiet   = time.Second
	settleMax     = 5 * time.Second
)

func schema(properties string, required ...string) json.RawMessage {
	if len(required) == 0 {
		return json.RawMessage(fmt.Sprintf(`{"type":"object","additionalProperties":false,"properties":{%s}}`, properties))
	}
	req, _ := json.Marshal(required)
	return json.RawMessage(fmt.Sprintf(`{"type":"object","additionalProperties":false,"properties":{%s},"required":%s}`, properties, req))
}

func (s *service) actions() []live.Action {
	noWait := time.Duration(-1)
	return []live.Action{
		{Name: "server.status", Input: schema(""), ReadOnly: true, Run: s.status},
		{Name: "server.start", Input: schema(timeoutSchema), Timeout: noWait, Run: s.lifecycle("start", defaultStartTimeout)},
		{Name: "server.stop", Input: schema(timeoutSchema), Timeout: noWait, Run: s.lifecycle("stop", defaultStopTimeout)},
		{Name: "server.restart", Input: schema(timeoutSchema), Restart: true, Timeout: noWait, Run: s.lifecycle("restart", defaultStartTimeout)},
		{Name: "server.kill", Input: schema(timeoutSchema), Timeout: noWait, Run: s.lifecycle("kill", defaultStopTimeout)},
		{Name: "server.command", Input: schema(`"command":{"type":"string","description":"One console command line, without newline."},
			"windowMs":{"type":"integer","minimum":0,"maximum":10000,"description":"How long to observe console output after sending, default 1500."}`, "command"), Run: s.command},
		{Name: "server.logs", Input: schema(`"cursor":{"type":"integer","minimum":0,"description":"Continue after this cursor from an earlier call. Omit to get the latest lines."},
			"limit":{"type":"integer","minimum":1,"maximum":500},
			"kind":{"type":"string","description":"Only this kind: log, error, state."},
			"resource":{"type":"string"},
			"contains":{"type":"string","description":"Only entries whose text contains this."},
			"pattern":{"type":"string","description":"Only entries whose text matches this RE2 regular expression."}`), ReadOnly: true, Run: s.logs},
		{Name: "server.ensure_up", Input: schema(timeoutSchema), Restart: true, Timeout: noWait, Run: s.ensureUp},
	}
}

type statusResult struct {
	Provider   string     `json:"provider,omitempty"`
	Address    string     `json:"address,omitempty"`
	Reachable  bool       `json:"reachable"`
	Since      *time.Time `json:"since,omitempty"`
	Hostname   string     `json:"hostname,omitempty"`
	Players    *int       `json:"players,omitempty"`
	MaxPlayers string     `json:"maxPlayers,omitempty"`
	Process    *info      `json:"process,omitempty"`
	Problem    string     `json:"problem,omitempty"`
}

func (s *service) status(ctx context.Context, _ json.RawMessage) (any, error) {
	result := statusResult{Address: s.env.Config.Server.Address}
	if s.p != nil {
		result.Provider = s.p.name()
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		i, err := s.p.info(callCtx)
		cancel()
		if err != nil {
			result.Problem = "provider: " + live.AsError(err).Message
		} else {
			i = withInfo(i)
			result.Process = &i
		}
	}
	if result.Address != "" {
		if dynamic, ok := s.fetch(ctx, "/dynamic.json"); ok {
			result.Reachable = true
			result.Hostname, _ = dynamic["hostname"].(string)
			if clients, ok := dynamic["clients"].(float64); ok {
				n := int(clients)
				result.Players = &n
			}
			result.MaxPlayers = fmt.Sprint(dynamic["sv_maxclients"])
		} else {
			result.Reachable = s.probe(ctx)
		}
		s.health.mu.Lock()
		if s.health.known {
			since := s.health.since
			result.Since = &since
		}
		s.health.mu.Unlock()
	} else {
		result.Problem = strings.TrimSpace(result.Problem + " server.address is not configured, so the game endpoint cannot be checked.")
	}
	return result, nil
}

type lifecycleArgs struct {
	TimeoutSec int `json:"timeoutSec"`
}

type lifecycleResult struct {
	Action      string `json:"action"`
	Done        bool   `json:"done"`
	AlreadyDone bool   `json:"alreadyDone,omitempty"`
	Cause       string `json:"cause,omitempty"`
	DurationMs  int64  `json:"durationMs"`
	Process     *info  `json:"process,omitempty"`
	// ScriptsReady tells whether resources answer, which comes after the game
	// endpoint does. It is absent when the companion cannot tell.
	ScriptsReady  *bool        `json:"scriptsReady,omitempty"`
	StartupErrors []live.Entry `json:"startupErrors,omitempty"`
	LastErrors    []live.Entry `json:"lastErrors,omitempty"`
	LastLines     []string     `json:"lastLines,omitempty"`
}

func (s *service) require(needAddress bool) error {
	if s.p == nil {
		return live.Errorf(live.CodeNotConfigured, "no server provider is configured").
			WithHint(`Set server.provider ("pterodactyl", "txadmin" or "process") in the live configuration, or start and stop the server yourself.`)
	}
	if needAddress && s.env.Config.Server.Address == "" {
		return live.Errorf(live.CodeNotConfigured, "server.address is not configured, so a start cannot be confirmed").
			WithHint("Set server.address (host:port of the game endpoint) in the live configuration.")
	}
	return nil
}

// foreign tells whether err comes from a local process provider that did not
// start the server that answers: another Lugo session, or a hand-started one.
func (s *service) foreign(ctx context.Context, err error) bool {
	if e := live.AsError(err); e == nil || e.Code != live.CodeUnavailable || s.p.name() != "process" {
		return false
	}
	if i, ierr := s.p.info(ctx); ierr != nil || i.State != stateOffline {
		return false
	}
	return s.probe(ctx)
}

func timeoutOf(sec, fallback int) time.Duration {
	if sec <= 0 {
		sec = fallback
	}
	return time.Duration(min(sec, 600)) * time.Second
}

func (s *service) lifecycle(signal string, fallback int) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, args json.RawMessage) (any, error) {
		var a lifecycleArgs
		if err := live.Decode(args, &a); err != nil {
			return nil, err
		}
		if err := s.require(signal == "start" || signal == "restart"); err != nil {
			return nil, err
		}
		return s.run(ctx, signal, timeoutOf(a.TimeoutSec, fallback))
	}
}

// run sends the order and returns only once its effect was observed.
func (s *service) run(ctx context.Context, signal string, timeout time.Duration) (*lifecycleResult, error) {
	started := time.Now()
	result := &lifecycleResult{Action: signal}
	before, beforeErr := s.p.info(ctx)
	wasUp := s.probe(ctx)
	switch {
	case signal == "start" && wasUp:
		result.Done, result.AlreadyDone = true, true
		return result, nil
	case (signal == "stop" || signal == "kill") && !wasUp && beforeErr == nil && before.State == stateOffline:
		result.Done, result.AlreadyDone, result.Process = true, true, &before
		return result, nil
	}
	cursor := s.env.Timeline.Cursor()
	if err := s.p.power(ctx, signal); err != nil {
		return nil, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var final info
	var err error
	if signal == "stop" || signal == "kill" {
		final, err = s.awaitDown(waitCtx)
	} else {
		// A restart is only confirmed once the old process went away: it may
		// still answer for a moment, and a quick one may have been missed
		// between two polls, which its lower uptime then shows.
		final, err = s.awaitUp(waitCtx, signal == "restart" && wasUp, before)
	}
	result.DurationMs = time.Since(started).Milliseconds()
	result.Process = &final
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errExited) {
			return nil, s.exited(signal, final.Exited, cursor)
		}
		return nil, s.unconfirmed(signal, timeout, cursor, err)
	}
	result.Done = true
	if signal == "start" || signal == "restart" {
		result.ScriptsReady = s.awaitScripts(waitCtx)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		s.settle(ctx, cursor)
		result.DurationMs = time.Since(started).Milliseconds()
		result.StartupErrors = s.errorsSince(cursor)
	}
	return result, nil
}

// unconfirmed builds the timeout error, with what the console said meanwhile.
func (s *service) unconfirmed(signal string, timeout time.Duration, cursor uint64, cause error) error {
	message := fmt.Sprintf("server.%s was accepted but its effect was not observed within %s: %v", signal, timeout, cause)
	hint := "Check server.logs and server.status before trying again."
	if errs := s.errorsSince(cursor); len(errs) > 0 {
		var texts []string
		for _, e := range errs[:min(len(errs), 3)] {
			texts = append(texts, cut(e.Text, 200))
		}
		hint = "Script errors seen meanwhile: " + strings.Join(texts, " | ") + ". " + hint
	}
	return live.Errorf(live.CodeTimeout, "%s", message).WithHint(hint)
}

var errExited = errors.New("the server process exited")

// exited reports a process that ended before it answered. The reason is
// usually in its last lines, such as a refused license key.
func (s *service) exited(signal, how string, cursor uint64) error {
	hint := "Check server.logs. Fix the cause before trying again."
	match, _ := live.Match{Source: live.SourceServer}.Compile()
	found, _, _ := s.env.Timeline.Since(cursor, func(e live.Entry) bool {
		return match(e) && (e.Kind == live.KindLog || e.Kind == live.KindError) && strings.TrimSpace(e.Text) != ""
	}, 0)
	var texts []string
	for _, e := range found[max(len(found)-5, 0):] {
		texts = append(texts, cut(e.Text, 200))
	}
	if len(texts) > 0 {
		hint = "Last console lines: " + strings.Join(texts, " | ") + ". " + hint
	}
	return live.Errorf(live.CodeFailed, "server.%s failed: the server process ended before it answered (%s)", signal, how).WithHint(hint)
}

func cut(text string, n int) string {
	if len(text) > n {
		return strings.ToValidUTF8(text[:n], "") + "…"
	}
	return text
}

// awaitUp waits for the server to answer. With needDown it first requires
// proof that the previous process is gone.
func (s *service) awaitUp(ctx context.Context, needDown bool, before info) (info, error) {
	var last info
	sawDown := !needDown
	for tick := 0; ; tick++ {
		up := s.probe(ctx)
		if ctx.Err() != nil {
			// A probe cut short by the deadline says nothing about the server.
			break
		}
		if !up {
			sawDown = true
		}
		if tick%2 == 0 || up {
			if i, err := s.p.info(ctx); err == nil {
				last = withInfo(i)
				if i.State != stateRunning && i.State != "" || before.Uptime > 0 && i.Uptime > 0 && i.Uptime < before.Uptime {
					sawDown = true
				}
			}
		}
		if up && sawDown {
			return last, nil
		}
		if !up && last.Exited != "" {
			return last, errExited
		}
		if sleep(ctx, pollInterval) != nil {
			break
		}
	}
	if !sawDown {
		return last, fmt.Errorf("the previous process was never seen going down")
	}
	return last, fmt.Errorf("the server never answered on %s", s.env.Config.Server.Address)
}

// awaitDown waits until nothing answers and the provider says offline.
func (s *service) awaitDown(ctx context.Context) (info, error) {
	var last info
	for {
		i, err := s.p.info(ctx)
		if err == nil {
			last = withInfo(i)
		}
		if ctx.Err() == nil && (err != nil || i.State == stateOffline) {
			if down := !s.probe(ctx); down && ctx.Err() == nil {
				return last, nil
			}
		}
		if sleep(ctx, pollInterval) != nil {
			return last, fmt.Errorf("the process is still %s", last.State)
		}
	}
}

// awaitScripts waits until the companion answers. The game endpoint does so
// from a network thread while the main thread is still starting resources,
// sometimes for a minute. Only silence is worth waiting for: any other failure
// means that the companion is missing or misconfigured.
func (s *service) awaitScripts(ctx context.Context) *bool {
	if s.env.Companion == nil || s.env.Config.Companion.URL == "" {
		return nil
	}
	err := s.env.Companion.Server(ctx, "companion.status", nil, nil)
	if err != nil && ctx.Err() == nil && live.AsError(err).Code != live.CodeTimeout {
		return nil
	}
	ready := err == nil
	return &ready
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// settle waits for the console to go quiet so that errors of resources still
// starting after the endpoint answered are not missed. It is bounded.
func (s *service) settle(ctx context.Context, cursor uint64) {
	deadline := time.Now().Add(settleMax)
	last, lastChange := s.env.Timeline.Cursor(), time.Now()
	for time.Now().Before(deadline) {
		if sleep(ctx, 200*time.Millisecond) != nil {
			return
		}
		if now := s.env.Timeline.Cursor(); now != last {
			last, lastChange = now, time.Now()
		} else if time.Since(lastChange) >= settleQuiet {
			return
		}
	}
}

func (s *service) errorsSince(cursor uint64) []live.Entry {
	match, _ := live.Match{Source: live.SourceServer, Kind: live.KindError}.Compile()
	found, _, _ := s.env.Timeline.Since(cursor, match, 20)
	return found
}

type commandArgs struct {
	Command  string `json:"command"`
	WindowMs *int   `json:"windowMs"`
}

type commandResult struct {
	Sent bool `json:"sent"`
	// Output is best effort: whatever the server logged in the window after the
	// command, which may include unrelated lines or miss a slow answer.
	Output     []string `json:"output"`
	OutputNote string   `json:"outputNote"`
	Companion  any      `json:"companion,omitempty"`
}

func (s *service) command(ctx context.Context, args json.RawMessage) (any, error) {
	var a commandArgs
	if err := live.Decode(args, &a); err != nil {
		return nil, err
	}
	line := strings.TrimSpace(a.Command)
	if line == "" || len(line) > maxCommandLength || strings.ContainsAny(line, "\n\r\x00") {
		return nil, live.Errorf(live.CodeInvalid, "command must be one non-empty line of at most %d characters without newline or NUL", maxCommandLength)
	}
	window := 1500 * time.Millisecond
	if a.WindowMs != nil {
		window = min(time.Duration(max(*a.WindowMs, 0))*time.Millisecond, maxWindow)
	}
	cursor := s.env.Timeline.Cursor()
	result := &commandResult{}
	sent := false
	if s.p != nil {
		err := s.p.command(ctx, line)
		if err != nil && !s.foreign(ctx, err) {
			return nil, err
		}
		if err != nil && s.env.Companion == nil {
			return nil, live.Errorf(live.CodeUnavailable, "the server answers, but this Lugo session did not start it, so its console is out of reach").
				WithHint("Its console belongs to the process that started it. Install lugo_companion (companion.install) to send commands through it, or stop that server and call server.ensure_up so this session owns its console.")
		}
		sent = err == nil
	}
	if !sent {
		if s.env.Companion == nil {
			return nil, s.require(false)
		}
		var out any
		if err := s.env.Companion.Server(ctx, "server.command", map[string]string{"command": line}, &out); err != nil {
			return nil, err
		}
		result.Companion = out
	}
	result.Sent = true
	_ = sleep(ctx, window)
	match, _ := live.Match{Source: live.SourceServer}.Compile()
	found, _, _ := s.env.Timeline.Since(cursor, func(e live.Entry) bool {
		return match(e) && (e.Kind == live.KindLog || e.Kind == live.KindError)
	}, 200)
	result.Output = make([]string, 0, len(found))
	for _, e := range found {
		result.Output = append(result.Output, e.Text)
	}
	result.OutputNote = fmt.Sprintf("Best effort: server console lines logged within %dms after the command, not guaranteed to be its answer.", window.Milliseconds())
	return result, nil
}

type logsArgs struct {
	Cursor   *uint64 `json:"cursor"`
	Limit    int     `json:"limit"`
	Kind     string  `json:"kind"`
	Resource string  `json:"resource"`
	Contains string  `json:"contains"`
	Pattern  string  `json:"pattern"`
}

func (s *service) logs(_ context.Context, args json.RawMessage) (any, error) {
	var a logsArgs
	if err := live.Decode(args, &a); err != nil {
		return nil, err
	}
	match, err := live.Match{Source: live.SourceServer, Kind: a.Kind, Resource: a.Resource, Contains: a.Contains, Pattern: a.Pattern}.Compile()
	if err != nil {
		return nil, err
	}
	limit := a.Limit
	if limit <= 0 {
		limit = logsLimit
	}
	limit = min(limit, 500)
	var entries []live.Entry
	var next uint64
	var dropped bool
	if a.Cursor != nil {
		entries, next, dropped = s.env.Timeline.Since(*a.Cursor, match, limit)
	} else {
		var all []live.Entry
		all, next, dropped = s.env.Timeline.Since(0, match, 0)
		entries = all[max(len(all)-limit, 0):]
		dropped = false
	}
	if entries == nil {
		entries = []live.Entry{}
	}
	return map[string]any{"entries": entries, "cursor": next, "dropped": dropped}, nil
}

func (s *service) ensureUp(ctx context.Context, args json.RawMessage) (any, error) {
	var a lifecycleArgs
	if err := live.Decode(args, &a); err != nil {
		return nil, err
	}
	if err := s.require(true); err != nil {
		return nil, err
	}
	timeout := timeoutOf(a.TimeoutSec, 180)
	deadline := time.Now().Add(timeout)
	started := time.Now()
	result := &lifecycleResult{Action: "none"}
	current, infoErr := s.p.info(ctx)
	if infoErr == nil {
		current = withInfo(current)
		result.Process = &current
	}
	if s.probe(ctx) {
		result.Done, result.Cause = true, "the server answers on its game endpoint, nothing to recover"
		return result, nil
	}
	if infoErr != nil {
		return nil, infoErr
	}
	result.LastErrors = s.recent(live.KindError, 5)
	for _, e := range s.recent(live.KindLog, 15) {
		result.LastLines = append(result.LastLines, cut(e.Text, 300))
	}
	var steps []string
	switch current.State {
	case stateOffline:
		result.Cause = "the process is not running: it crashed or was stopped"
		steps = []string{"start"}
	case stateStarting:
		// Give a slow start the chance to finish before interfering with it.
		grace, cancel := context.WithTimeout(ctx, timeout/2)
		_, err := s.awaitUp(grace, false, current)
		cancel()
		if err == nil {
			result.Action, result.Done, result.Cause = "waited", true, "the server was still starting and now answers"
			result.DurationMs = time.Since(started).Milliseconds()
			return result, nil
		}
		result.Cause = "the process stayed in the starting state without answering: startup is stuck"
		steps = []string{"kill", "start"}
	default:
		result.Cause = "the process is running but its game endpoint does not answer: it is hung"
		steps = []string{"kill", "start"}
	}
	for _, step := range steps {
		outcome, err := s.run(ctx, step, max(time.Until(deadline), 10*time.Second))
		if err != nil {
			return nil, err
		}
		result.Process, result.StartupErrors = outcome.Process, outcome.StartupErrors
	}
	result.Action = "restarted"
	if len(steps) == 1 {
		result.Action = "started"
	}
	result.Done = true
	result.DurationMs = time.Since(started).Milliseconds()
	return result, nil
}
