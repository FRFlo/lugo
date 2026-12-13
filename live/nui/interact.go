package nui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FRFlo/lugo/live"
)

// outcome is what an interaction reports. confirmed is true only when the page
// was seen to receive the input (or, for synthetic and DOM actions, when the
// events were dispatched), never because the call returned.
type outcome struct {
	Resource  string         `json:"resource"`
	Target    *brief         `json:"target,omitempty"`
	Method    string         `json:"method"`
	Confirmed bool           `json:"confirmed"`
	Received  map[string]int `json:"received,omitempty"`
	Detail    map[string]any `json:"detail,omitempty"`
	Note      string         `json:"note,omitempty"`
}

const (
	methodInput     = "input"
	methodSynthetic = "synthetic"
	methodDOM       = "dom"
	syntheticNote   = "Synthetic DOM events were dispatched in the page; handlers ran but the events are untrusted and the game saw no input."
	notReceivedHint = "The game may not deliver DevTools input to this page. Retry with synthetic true to dispatch DOM events instead."
)

type targeted struct {
	base
	locator
	TimeoutMs int  `json:"timeoutMs"`
	Synthetic bool `json:"synthetic"`
}

func (t targeted) options(enabled bool) locateOptions {
	return locateOptions{timeout: timeout(t.TimeoutMs, defaultLocate), enabled: enabled}
}

func newOutcome(t *target, method string) *outcome {
	return &outcome{Resource: t.resource, Target: t.el.brief(), Method: method}
}

// probed runs act while the page counts the given events on the element. A
// page that navigated meanwhile cannot say, which is reported as unconfirmed.
func (t *target) probed(ctx context.Context, ref string, types []string, act func() error) (received map[string]int, known bool, err error) {
	if err := t.p.dom(ctx, t.f, "startProbe", map[string]any{"ref": ref, "types": types}, nil); err != nil {
		return nil, false, err
	}
	actErr := act()
	// Wheel events travel through the compositor and reach the page a moment later.
	if slices.Contains(types, "wheel") {
		pause(ctx, 150*time.Millisecond)
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	var out struct {
		Received map[string]int `json:"received"`
		Lost     bool           `json:"lost"`
	}
	if err := t.p.dom(stop, t.f, "stopProbe", nil, &out); err != nil || out.Lost {
		return nil, false, actErr
	}
	return out.Received, true, actErr
}

func (t *target) synthetic(ctx context.Context, arg map[string]any, out any) error {
	arg["ref"] = t.el.Ref
	arg["x"], arg["y"] = t.el.Center.X, t.el.Center.Y
	return t.p.dom(ctx, t.f, "synthetic", arg, out)
}

func (f *feature) click(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		targeted
		Button     string `json:"button"`
		ClickCount int    `json:"clickCount"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	button := map[string]struct {
		cdp   string
		code  int
		event string
	}{"": {"left", 0, "click"}, "left": {"left", 0, "click"}, "middle": {"middle", 1, "auxclick"}, "right": {"right", 2, "contextmenu"}}[a.Button]
	if button.cdp == "" {
		return nil, live.Errorf(live.CodeInvalid, "button must be left, middle or right")
	}
	clicks := max(a.ClickCount, 1)
	_, t, err := f.target(ctx, a.base, a.locator, a.options(true), !a.Synthetic)
	if err != nil {
		return nil, err
	}
	if a.Synthetic {
		if err := t.synthetic(ctx, map[string]any{"kind": "click", "button": button.code, "clickCount": clicks}, nil); err != nil {
			return nil, err
		}
		res := newOutcome(t, methodSynthetic)
		res.Confirmed, res.Note = true, syntheticNote
		return res, nil
	}
	at := t.abs(t.el.Center.X, t.el.Center.Y)
	received, known, err := t.probed(ctx, t.el.Ref, []string{"mousedown", "mouseup", button.event}, func() error {
		return t.p.withFocus(ctx, func() error {
			if err := t.p.mouse(ctx, "mouseMoved", at.X, at.Y, "none", 0, 0); err != nil {
				return err
			}
			for i := 1; i <= clicks; i++ {
				if err := t.p.mouse(ctx, "mousePressed", at.X, at.Y, button.cdp, i, 1); err != nil {
					return err
				}
				if err := t.p.mouse(ctx, "mouseReleased", at.X, at.Y, button.cdp, i, 0); err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	res := newOutcome(t, methodInput)
	res.Received = received
	if known && received["mousedown"] == 0 {
		return nil, live.Errorf(live.CodeFailed, "the page did not receive the click on %s", t.el).WithHint(notReceivedHint)
	}
	res.Confirmed = known
	if !known {
		res.Note = "The page changed during the click, so its reception could not be verified."
	}
	return res, nil
}

func (f *feature) hover(ctx context.Context, raw json.RawMessage) (any, error) {
	var a targeted
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	_, t, err := f.target(ctx, a.base, a.locator, a.options(false), !a.Synthetic)
	if err != nil {
		return nil, err
	}
	if a.Synthetic {
		if err := t.synthetic(ctx, map[string]any{"kind": "hover"}, nil); err != nil {
			return nil, err
		}
		res := newOutcome(t, methodSynthetic)
		res.Confirmed, res.Note = true, syntheticNote
		return res, nil
	}
	at := t.abs(t.el.Center.X, t.el.Center.Y)
	received, known, err := t.probed(ctx, t.el.Ref, []string{"mouseover", "mousemove", "pointermove"}, func() error {
		return t.p.withFocus(ctx, func() error { return t.p.mouse(ctx, "mouseMoved", at.X, at.Y, "none", 0, 0) })
	})
	if err != nil {
		return nil, err
	}
	if known && received["mouseover"]+received["mousemove"]+received["pointermove"] == 0 {
		return nil, live.Errorf(live.CodeFailed, "the page did not see the pointer over %s", t.el).WithHint(notReceivedHint)
	}
	res := newOutcome(t, methodInput)
	res.Received, res.Confirmed = received, known
	return res, nil
}

func (f *feature) fill(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		targeted
		Value string `json:"value"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	_, t, err := f.target(ctx, a.base, a.locator, a.options(true), false)
	if err != nil {
		return nil, err
	}
	if !t.el.Editable {
		return nil, live.Errorf(live.CodeInvalid, "%s is not a text field", t.el).WithHint("Use nui.click for buttons and nui.select for <select> elements.")
	}
	res := newOutcome(t, methodInput)
	if a.Synthetic {
		res.Method, res.Note = methodSynthetic, syntheticNote
		if err := t.synthetic(ctx, map[string]any{"kind": "fill", "value": a.Value}, nil); err != nil {
			return nil, err
		}
	} else if err := t.typeText(ctx, a.Value); err != nil {
		return nil, err
	}
	var read struct {
		Value  string `json:"value"`
		Secret bool   `json:"secret"`
		Length int    `json:"length"`
	}
	if err := t.p.dom(ctx, t.f, "readValue", map[string]any{"ref": t.el.Ref}, &read); err != nil {
		return nil, err
	}
	want := len(utf16.Encode([]rune(a.Value)))
	switch {
	case read.Secret && read.Length == want:
		res.Confirmed, res.Note = true, "Password field: only the length was verified."
	case !read.Secret && read.Value == a.Value:
		res.Confirmed = true
		res.Detail = map[string]any{"value": read.Value}
	case !read.Secret && strings.ReplaceAll(read.Value, "\n", "") == strings.ReplaceAll(strings.ReplaceAll(a.Value, "\r\n", "\n"), "\n", ""):
		res.Confirmed = true
		res.Detail = map[string]any{"value": read.Value}
	default:
		shown := read.Value
		if read.Secret {
			shown = fmt.Sprintf("%d characters", read.Length)
		}
		return nil, live.Errorf(live.CodeFailed, "the field holds %q after typing instead of the requested text", truncate(shown, 80)).
			WithHint("The field may reformat its input (masks, limits). Read it with nui.snapshot.")
	}
	return res, nil
}

// typeText focuses a field, selects its content and replaces it, as a user
// pressing Control+A and typing would.
func (t *target) typeText(ctx context.Context, text string) error {
	var focus struct {
		Focused bool `json:"focused"`
	}
	return t.p.withFocus(ctx, func() error {
		if err := t.p.dom(ctx, t.f, "focus", map[string]any{"ref": t.el.Ref, "select": true}, &focus); err != nil {
			return err
		}
		if !focus.Focused {
			return live.Errorf(live.CodeFailed, "%s did not take the focus", t.el).WithHint("Click it first, or retry with synthetic true.")
		}
		if text == "" {
			return t.p.key(ctx, chord{keyDef: namedKeys["backspace"]})
		}
		return t.p.c.call(ctx, "", "Input.insertText", map[string]any{"text": text}, nil)
	})
}

func (f *feature) selectOption(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		targeted
		Option string `json:"option"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	_, t, err := f.target(ctx, a.base, a.locator, a.options(true), false)
	if err != nil {
		return nil, err
	}
	var chosen struct {
		Value     string `json:"value"`
		Label     string `json:"label"`
		Confirmed bool   `json:"confirmed"`
	}
	if err := t.p.dom(ctx, t.f, "selectOption", map[string]any{"ref": t.el.Ref, "option": a.Option}, &chosen); err != nil {
		return nil, err
	}
	res := newOutcome(t, methodDOM)
	res.Confirmed = chosen.Confirmed
	res.Detail = map[string]any{"value": chosen.Value, "label": chosen.Label}
	res.Note = "A native <select> popup cannot be driven in an off-screen browser, so its value was set and input and change events were dispatched."
	return res, nil
}

func (f *feature) press(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		targeted
		Key string `json:"key"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	c, err := parseChord(a.Key)
	if err != nil {
		return nil, err
	}
	m, err := f.manager(a.Client)
	if err != nil {
		return nil, err
	}
	l, err := m.resolve(ctx, a.Resource)
	if err != nil {
		return nil, err
	}
	t := &target{located: l}
	res := &outcome{Resource: l.resource, Method: methodInput, Detail: map[string]any{"key": a.Key}}
	if !a.locator.empty() {
		el, err := l.find(ctx, a.locator, a.options(false))
		if err != nil {
			return nil, err
		}
		t.el, res.Target = *el, el.brief()
		if err := l.p.dom(ctx, l.f, "focus", map[string]any{"ref": el.Ref}, nil); err != nil {
			return nil, err
		}
	}
	if a.Synthetic {
		arg := map[string]any{"kind": "press", "key": c.key, "code": c.code, "ctrl": c.ctrl, "shift": c.shift, "alt": c.alt, "meta": c.meta}
		if t.el.Ref != "" {
			arg["ref"] = t.el.Ref
		}
		if err := l.p.dom(ctx, l.f, "synthetic", arg, nil); err != nil {
			return nil, err
		}
		res.Method, res.Confirmed, res.Note = methodSynthetic, true, syntheticNote
		return res, nil
	}
	received, known, err := t.probed(ctx, "", []string{"keydown"}, func() error {
		return l.p.withFocus(ctx, func() error { return l.p.key(ctx, c) })
	})
	if err != nil {
		return nil, err
	}
	if known && received["keydown"] == 0 {
		return nil, live.Errorf(live.CodeFailed, "no key press reached the page of %s", l.resource).
			WithHint("The focus may be in another frame. " + notReceivedHint)
	}
	res.Received, res.Confirmed = received, known
	return res, nil
}

type scrollPosition struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	MaxX float64 `json:"maxX"`
	MaxY float64 `json:"maxY"`
	Box  string  `json:"scroller"`
}

func (f *feature) scroll(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		targeted
		DeltaX float64 `json:"deltaX"`
		DeltaY float64 `json:"deltaY"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	if a.DeltaX == 0 && a.DeltaY == 0 {
		return nil, live.Errorf(live.CodeInvalid, "give deltaX or deltaY")
	}
	m, err := f.manager(a.Client)
	if err != nil {
		return nil, err
	}
	l, err := m.resolve(ctx, a.Resource)
	if err != nil {
		return nil, err
	}
	t := &target{located: l}
	res := &outcome{Resource: l.resource, Method: methodInput}
	at := point{}
	if a.locator.empty() {
		var info struct {
			Viewport struct{ W, H float64 } `json:"viewport"`
		}
		if err := l.p.dom(ctx, l.f, "frameInfo", nil, &info); err != nil {
			return nil, err
		}
		at = point{info.Viewport.W / 2, info.Viewport.H / 2}
	} else {
		el, err := l.find(ctx, a.locator, a.options(false))
		if err != nil {
			return nil, err
		}
		t.el, res.Target, at = *el, el.brief(), el.Center
	}
	ref := map[string]any{"ref": t.el.Ref}
	var before, after scrollPosition
	if err := l.p.dom(ctx, l.f, "scrollState", ref, &before); err != nil {
		return nil, err
	}
	if a.Synthetic {
		arg := map[string]any{"kind": "scroll", "dx": a.DeltaX, "dy": a.DeltaY}
		if t.el.Ref != "" {
			arg["ref"] = t.el.Ref
		}
		if err := l.p.dom(ctx, l.f, "synthetic", arg, nil); err != nil {
			return nil, err
		}
		res.Method, res.Confirmed, res.Note = methodSynthetic, true, syntheticNote
	} else {
		if t.off, err = l.p.offset(ctx, l.f); err != nil {
			return nil, err
		}
		abs := t.abs(at.X, at.Y)
		received, known, err := t.probed(ctx, t.el.Ref, []string{"wheel"}, func() error { return l.p.wheel(ctx, abs.X, abs.Y, a.DeltaX, a.DeltaY) })
		if err != nil {
			return nil, err
		}
		if known && received["wheel"] == 0 {
			return nil, live.Errorf(live.CodeFailed, "the page did not receive the wheel event").WithHint(notReceivedHint)
		}
		res.Received, res.Confirmed = received, known
	}
	// Smooth scrolling animates for a moment: wait for the position to settle.
	after = before
	for elapsed, stable := 0, 0; elapsed < 800 && pause(ctx, 80*time.Millisecond); {
		elapsed += 80
		var now scrollPosition
		if err := l.p.dom(ctx, l.f, "scrollState", ref, &now); err != nil {
			return nil, err
		}
		if now == after {
			stable++
		} else {
			stable = 0
		}
		after = now
		if stable >= 2 && (after != before || elapsed >= 240) {
			break
		}
	}
	res.Detail = map[string]any{"before": before, "after": after, "moved": after.X != before.X || after.Y != before.Y}
	if after == before {
		res.Note = strings.TrimSpace(res.Note + " The position did not change: the element may be at its scroll limit or not scrollable.")
	}
	return res, nil
}

func (f *feature) drag(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		base
		From      locator  `json:"from"`
		To        *locator `json:"to"`
		DX        float64  `json:"dx"`
		DY        float64  `json:"dy"`
		TimeoutMs int      `json:"timeoutMs"`
		Synthetic bool     `json:"synthetic"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	if (a.To == nil) == (a.DX == 0 && a.DY == 0) {
		return nil, live.Errorf(live.CodeInvalid, "give either to, or dx and dy")
	}
	opt := locateOptions{timeout: timeout(a.TimeoutMs, defaultLocate)}
	_, t, err := f.target(ctx, a.base, a.From, opt, !a.Synthetic)
	if err != nil {
		return nil, err
	}
	end := point{t.el.Center.X + a.DX, t.el.Center.Y + a.DY}
	var dest *element
	if a.To != nil {
		if dest, err = t.find(ctx, *a.To, opt); err != nil {
			return nil, err
		}
		end = dest.Center
	}
	res := newOutcome(t, methodInput)
	if a.Synthetic {
		if err := t.synthetic(ctx, map[string]any{"kind": "drag", "toX": end.X, "toY": end.Y}, nil); err != nil {
			return nil, err
		}
		res.Method, res.Confirmed, res.Note = methodSynthetic, true, syntheticNote+" Native HTML5 drag and drop is emulated with DragEvent."
		return res, nil
	}
	from, to := t.abs(t.el.Center.X, t.el.Center.Y), t.abs(end.X, end.Y)
	received, known, err := t.probed(ctx, "", []string{"mousedown", "mouseup"}, func() error {
		return t.p.withFocus(ctx, func() error {
			if err := t.p.mouse(ctx, "mouseMoved", from.X, from.Y, "none", 0, 0); err != nil {
				return err
			}
			if err := t.p.mouse(ctx, "mousePressed", from.X, from.Y, "left", 1, 1); err != nil {
				return err
			}
			const steps = 8
			for i := 1; i <= steps; i++ {
				x, y := from.X+(to.X-from.X)*float64(i)/steps, from.Y+(to.Y-from.Y)*float64(i)/steps
				if err := t.p.mouse(ctx, "mouseMoved", x, y, "left", 0, 1); err != nil {
					return err
				}
				pause(ctx, 16*time.Millisecond)
			}
			return t.p.mouse(ctx, "mouseReleased", to.X, to.Y, "left", 1, 0)
		})
	})
	if err != nil {
		return nil, err
	}
	if known && (received["mousedown"] == 0 || received["mouseup"] == 0) {
		return nil, live.Errorf(live.CodeFailed, "the page did not receive the press and release of the drag").WithHint(notReceivedHint)
	}
	res.Received, res.Confirmed = received, known
	res.Note = "Mouse events were sent. Native HTML5 drag and drop may need synthetic true in an off-screen browser."
	return res, nil
}

func (f *feature) wait(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		base
		locator
		State     string `json:"state"`
		TimeoutMs int    `json:"timeoutMs"`
	}
	if err := live.Decode(raw, &a); err != nil {
		return nil, err
	}
	if a.State == "" {
		a.State = "visible"
	}
	if !slices.Contains([]string{"visible", "hidden", "enabled"}, a.State) {
		return nil, live.Errorf(live.CodeInvalid, "state must be visible, hidden or enabled")
	}
	if a.locator.empty() {
		return nil, live.Errorf(live.CodeInvalid, "give ref, selector, role, name or text")
	}
	m, err := f.manager(a.Client)
	if err != nil {
		return nil, err
	}
	l, err := m.resolve(ctx, a.Resource)
	if err != nil {
		return nil, err
	}
	limit := timeout(a.TimeoutMs, 5*time.Second)
	started := time.Now()
	last := "no element matched"
	for {
		var res findResult
		err := l.p.dom(ctx, l.f, "find", findSpec{locator: a.locator, Lenient: true}, &res)
		if err != nil && live.AsError(err).Code != live.CodeNotFound {
			return nil, err
		}
		shown := err == nil && res.Status == "ok" && res.Element.Visible
		met := false
		switch a.State {
		case "visible":
			met = shown
		case "enabled":
			met = shown && res.Element.Enabled
		case "hidden":
			met = !shown
		}
		if err == nil && res.Status != "none" {
			last = "the element matched, " + map[bool]string{true: "visible", false: "not visible"}[shown]
		}
		if met {
			out := map[string]any{"resource": l.resource, "met": true, "state": a.State, "waitedMs": time.Since(started).Milliseconds()}
			if shown {
				out["target"] = res.Element.brief()
			}
			return out, nil
		}
		if time.Since(started) >= limit || !pause(ctx, 100*time.Millisecond) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, live.Errorf(live.CodeTimeout, "%s was not %s after %s (%s)", a.locator, a.State, limit, last)
		}
	}
}
