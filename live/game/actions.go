package game

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

type base struct {
	Client string `json:"client"`
}

func (b base) clientName() string { return b.Client }

type needs int

const (
	anySystem needs = iota // works on every system: the console is a TCP port
	windowsOnly
	withInput // also needs the emergency stop
)

// handle decodes the arguments, selects the client and runs f.
func handle[A interface{ clientName() string }](m *manager, need needs, f func(context.Context, *target, A) (any, error)) func(context.Context, json.RawMessage) (any, error) {
	return handleWith(m, need, m.client, f)
}

func handleWith[A interface{ clientName() string }](m *manager, need needs, pick func(string) (*target, error), f func(context.Context, *target, A) (any, error)) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var a A
		if err := live.Decode(raw, &a); err != nil {
			return nil, err
		}
		if need >= windowsOnly {
			if err := m.requireSystem(); err != nil {
				return nil, err
			}
		}
		if need == withInput {
			if err := m.emergency.allowInput(); err != nil {
				return nil, err
			}
		}
		t, err := pick(a.clientName())
		if err != nil {
			return nil, err
		}
		return f(ctx, t, a)
	}
}

type launchArgs struct {
	base
	Address    string `json:"address"`
	TimeoutSec int    `json:"timeoutSec"`
}

type closeArgs struct {
	base
	TimeoutSec int `json:"timeoutSec"`
}

type commandArgs struct {
	base
	Command string `json:"command"`
	WaitMs  int    `json:"waitMs"`
}

type logsArgs struct {
	base
	Cursor     *uint64 `json:"cursor"`
	Limit      int     `json:"limit"`
	Contains   string  `json:"contains"`
	ErrorsOnly bool    `json:"errorsOnly"`
}

type keyArgs struct {
	base
	keyStep
	Sequence []keyStep `json:"sequence"`
}

type typeArgs struct {
	base
	Text    string `json:"text"`
	DelayMs int    `json:"delayMs"`
}

type mouseAction struct {
	base
	mouseArgs
}

type captureArgs struct {
	base
	Region   *region `json:"region"`
	MaxWidth int     `json:"maxWidth"`
}

type recordAction struct {
	base
	Action string `json:"action"`
	recordArgs
}

const long = 11 * time.Minute

func (m *manager) actions() []live.Action {
	act := func(name, schema string, run func(context.Context, json.RawMessage) (any, error)) live.Action {
		return live.Action{Name: name, Input: json.RawMessage(schema), Local: true, Run: run}
	}
	status := act("game.status", obj("", ""), handleWith(m, anySystem, m.clientOrLocal, func(ctx context.Context, t *target, _ base) (any, error) {
		return m.status(ctx, t)
	}))
	status.ReadOnly = true
	launch := act("game.launch", obj("", addressProp, timeoutProp), handleWith(m, windowsOnly, m.clientOrLocal, func(ctx context.Context, t *target, a launchArgs) (any, error) {
		address, err := m.address(a.Address)
		if e := live.AsError(err); e != nil && (e.Code != live.CodeNotConfigured || t.cfg.Game == "") {
			return nil, err
		}
		wait, err := seconds(a.TimeoutSec, 90, int(maxWait.Seconds()))
		if err != nil {
			return nil, err
		}
		return m.launch(ctx, t, address, wait)
	}))
	launch.Restart, launch.Timeout = true, long
	connect := act("game.connect", obj("", addressProp, timeoutProp), handleWith(m, windowsOnly, m.clientOrLocal, func(ctx context.Context, t *target, a launchArgs) (any, error) {
		address, wait, err := m.joinArgs(a)
		if err != nil {
			return nil, err
		}
		return m.connect(ctx, t, address, wait)
	}))
	connect.Restart, connect.Timeout = true, long
	disconnect := act("game.disconnect", obj("", ""), handle(m, windowsOnly, func(ctx context.Context, t *target, _ base) (any, error) {
		return m.disconnect(ctx, t)
	}))
	reconnect := act("game.reconnect", obj("", addressProp, timeoutProp), handle(m, windowsOnly, func(ctx context.Context, t *target, a launchArgs) (any, error) {
		address, wait, err := m.joinArgs(a)
		if err != nil {
			return nil, err
		}
		if c := m.probe(ctx, t, true); c.connected {
			if _, err := m.disconnect(ctx, t); err != nil {
				return nil, err
			}
		}
		return m.connect(ctx, t, address, wait)
	}))
	reconnect.Restart, reconnect.Timeout = true, long
	closing := act("game.close", obj("", `"timeoutSec":{"type":"integer","minimum":1,"maximum":120,"description":"Seconds granted to the graceful quit before FiveM processes are terminated. Default 15."}`), handleWith(m, windowsOnly, m.clientOrLocal, func(ctx context.Context, t *target, a closeArgs) (any, error) {
		grace, err := seconds(a.TimeoutSec, 15, closeGraceMax)
		if err != nil {
			return nil, err
		}
		return m.close(ctx, t, grace)
	}))
	closing.Timeout = 5 * time.Minute
	ensure := act("game.ensure_ready", obj("", addressProp, timeoutProp), handle(m, windowsOnly, func(ctx context.Context, t *target, a launchArgs) (any, error) {
		address, wait, err := m.joinArgs(a)
		if err != nil {
			return nil, err
		}
		return m.ensureReady(ctx, t, address, wait)
	}))
	ensure.Restart, ensure.Timeout = true, long
	command := act("game.command", obj("command", `"command":{"type":"string","minLength":1,"maxLength":1000,"description":"One console command line without semicolons, for example: r_disableRenderThread true"}`,
		`"waitMs":{"type":"integer","minimum":0,"maximum":5000,"description":"How long to collect console output after sending. Default 500."}`), handle(m, anySystem, m.command))
	logs := act("game.logs", obj("", `"cursor":{"type":"integer","minimum":0,"description":"Return entries after this sequence number. Without it, the most recent entries are returned."}`,
		`"limit":{"type":"integer","minimum":1,"maximum":500,"description":"Default 100."}`,
		`"contains":{"type":"string","description":"Keep entries whose text contains this."}`,
		`"errorsOnly":{"type":"boolean","description":"Keep script and engine errors only."}`), handle(m, anySystem, m.logs))
	logs.ReadOnly = true
	keys := act("game.key", obj("", `"keys":{"type":"string","description":"A key or a combination joined by +, for example W, E, F1, ESC, SPACE, LSHIFT, UP, MOUSE1 or CTRL+A. Names are physical keys of a US layout. Windows keys, ALT+F4, ALT+TAB and CTRL+ESC are refused."}`,
		`"mode":{"enum":["press","down","up"],"description":"press (default) presses and releases; down keeps the keys held (released by up, a focus loss, an emergency stop or after 30 seconds); up releases them."}`,
		`"durationMs":{"type":"integer","minimum":0,"maximum":10000,"description":"How long press holds the keys. Default 50."}`,
		`"afterMs":{"type":"integer","minimum":0,"maximum":5000,"description":"Pause after this step."}`,
		`"sequence":{"type":"array","maxItems":64,"description":"Several steps in order (at most 60 seconds in total), instead of keys.","items":`+stepSchema+`}`), handle(m, withInput, m.keys))
	typing := act("game.type", obj("text", `"text":{"type":"string","minLength":1,"maxLength":256,"description":"Unicode text typed into the focused field (chat, NUI input). No control characters: use game.key for ENTER."}`,
		`"delayMs":{"type":"integer","minimum":0,"maximum":200,"description":"Pause between characters. Default 15."}`), handle(m, withInput, m.typeText))
	mouse := act("game.mouse", obj("action", `"action":{"enum":["move","click","wheel","drag"]}`,
		`"x":{"type":"integer","description":"Pixels from the left of the game's client area."}`, `"y":{"type":"integer","description":"Pixels from the top of the game's client area."}`,
		`"dx":{"type":"integer","description":"move only: relative movement in pixels, what the game camera reads."}`, `"dy":{"type":"integer"}`,
		`"button":{"enum":["left","right","middle","x1","x2"],"description":"Default left."}`,
		`"clicks":{"type":"integer","minimum":1,"maximum":3,"description":"click only. Default 1."}`,
		`"delta":{"type":"integer","minimum":-20,"maximum":20,"description":"wheel only: notches, positive scrolls up."}`,
		`"toX":{"type":"integer","description":"drag only: end point."}`, `"toY":{"type":"integer"}`,
		`"durationMs":{"type":"integer","minimum":0,"maximum":5000,"description":"drag only. Default 300."}`), handle(m, withInput, m.mouse))
	capture := act("game.capture", obj("", `"region":{"type":"object","additionalProperties":false,"required":["x","y","width","height"],"description":"Part of the client area, in pixels.","properties":{"x":{"type":"integer"},"y":{"type":"integer"},"width":{"type":"integer"},"height":{"type":"integer"}}}`,
		`"maxWidth":{"type":"integer","minimum":1,"maximum":7680,"description":"Shrink the image to this width. Default: full size."}`), handle(m, windowsOnly, m.capture))
	record := act("game.record", obj("action", `"action":{"enum":["start","stop"]}`,
		`"fps":{"type":"integer","minimum":1,"maximum":10,"description":"start only. Default 5."}`,
		`"maxSeconds":{"type":"integer","minimum":1,"maximum":30,"description":"start only: the recording stops by itself. Default 10."}`,
		`"maxWidth":{"type":"integer","minimum":64,"maximum":1920,"description":"start only. Default 640."}`), handle(m, windowsOnly, m.record))
	return []live.Action{status, launch, connect, disconnect, reconnect, closing, ensure, command, logs, keys, typing, mouse, capture, record}
}

const (
	addressProp = `"address":{"type":"string","description":"host:port to join. Defaults to server.address; only that address or this computer is accepted."}`
	timeoutProp = `"timeoutSec":{"type":"integer","minimum":1,"maximum":600,"description":"Deadline of the whole action. Default 90 to 120."}`
	stepSchema  = `{"type":"object","additionalProperties":false,"required":["keys"],"properties":{"keys":{"type":"string"},"mode":{"enum":["press","down","up"]},"durationMs":{"type":"integer","minimum":0,"maximum":10000},"afterMs":{"type":"integer","minimum":0,"maximum":5000}}}`
)

// obj builds the input schema of an action: the client property, then props.
func obj(required string, props ...string) string {
	all := []string{`"client":{"type":"string","description":"Declared client name. Default: the first client."}`}
	for _, p := range props {
		if p != "" {
			all = append(all, p)
		}
	}
	req := ""
	if required != "" {
		req = `,"required":["` + strings.ReplaceAll(required, " ", `","`) + `"]`
	}
	return `{"type":"object","additionalProperties":false` + req + `,"properties":{` + strings.Join(all, ",") + `}}`
}

func (m *manager) joinArgs(a launchArgs) (string, time.Duration, error) {
	address, err := m.address(a.Address)
	if err != nil {
		return "", 0, err
	}
	wait, err := seconds(a.TimeoutSec, int(defaultWait.Seconds()), int(maxWait.Seconds()))
	return address, wait, err
}

func (m *manager) command(ctx context.Context, t *target, a commandArgs) (any, error) {
	line := strings.TrimSpace(a.Command)
	word := strings.ToLower(strings.Fields(line + " x")[0])
	switch {
	case line == "" || len(line) > maxCommandLine || strings.ContainsAny(line, "\r\n\x00;"):
		return nil, live.Errorf(live.CodeInvalid, "command must be one line of at most %d characters without ';'", maxCommandLine)
	case word == "loadlib":
		return nil, live.Errorf(live.CodeNotAllowed, "loadlib loads native code into the game and is refused")
	case a.WaitMs < 0 || a.WaitMs > 5000:
		return nil, live.Errorf(live.CodeInvalid, "waitMs is 0 to 5000")
	}
	wait := time.Duration(a.WaitMs) * time.Millisecond
	if a.WaitMs == 0 {
		wait = 500 * time.Millisecond
	}
	entries, known, err := t.console.execute(ctx, line, wait)
	if err != nil {
		return nil, err
	}
	return map[string]any{"sent": true, "knownCommand": known, "output": entries}, nil
}

func (m *manager) logs(_ context.Context, t *target, a logsArgs) (any, error) {
	if a.Limit < 0 || a.Limit > 500 {
		return nil, live.Errorf(live.CodeInvalid, "limit is 1 to 500")
	}
	limit := a.Limit
	if limit == 0 {
		limit = 100
	}
	match, err := live.Match{Source: live.SourceClient, Client: t.cfg.Name, Contains: a.Contains}.Compile()
	if err != nil {
		return nil, err
	}
	filter := func(e live.Entry) bool {
		return match(e) && (e.Kind == live.KindLog || e.Kind == live.KindError) && (!a.ErrorsOnly || e.Kind == live.KindError)
	}
	var cursor uint64
	if a.Cursor != nil {
		cursor = *a.Cursor
	}
	entries, next, dropped := m.env.Timeline.Since(cursor, filter, 0)
	if a.Cursor == nil && len(entries) > limit {
		entries = entries[len(entries)-limit:]
	} else if len(entries) > limit {
		entries = entries[:limit]
		next = entries[limit-1].Seq
	}
	return map[string]any{"entries": entries, "cursor": next, "dropped": dropped}, nil
}

type inputResult struct {
	Done bool     `json:"done"`
	Held []string `json:"heldKeys"`
}

func (m *manager) keys(ctx context.Context, t *target, a keyArgs) (any, error) {
	steps := a.Sequence
	if (len(steps) == 0) == (a.Keys == "") {
		return nil, live.Errorf(live.CodeInvalid, "give either keys or sequence")
	}
	if len(steps) == 0 {
		steps = []keyStep{a.keyStep}
	}
	plan, err := planKeys(steps)
	if err != nil {
		return nil, err
	}
	if err := t.input.play(ctx, plan); err != nil {
		return nil, err
	}
	return inputResult{true, t.input.heldNames()}, nil
}

func (m *manager) typeText(ctx context.Context, t *target, a typeArgs) (any, error) {
	delay := time.Duration(a.DelayMs) * time.Millisecond
	if a.DelayMs == 0 {
		delay = 15 * time.Millisecond
	}
	if err := t.input.typeText(ctx, a.Text, delay); err != nil {
		return nil, err
	}
	return inputResult{true, t.input.heldNames()}, nil
}

func (m *manager) mouse(ctx context.Context, t *target, a mouseAction) (any, error) {
	if err := t.input.mouse(ctx, a.mouseArgs); err != nil {
		return nil, err
	}
	return inputResult{true, t.input.heldNames()}, nil
}

func (m *manager) capture(ctx context.Context, t *target, a captureArgs) (any, error) {
	return m.capturePNG(ctx, t, a.Region, a.MaxWidth)
}

func (m *manager) record(ctx context.Context, t *target, a recordAction) (any, error) {
	switch a.Action {
	case "start":
		return m.startRecording(ctx, t, a.recordArgs)
	case "stop":
		return m.stopRecording(t)
	}
	return nil, live.Errorf(live.CodeInvalid, "action must be start or stop")
}

func writeFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}
