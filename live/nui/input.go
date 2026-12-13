package nui

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/FRFlo/lugo/live"
)

// keyDef describes a key the way Input.dispatchKeyEvent expects it.
type keyDef struct {
	key, code string
	vk        int
	text      string
}

var namedKeys = map[string]keyDef{
	"enter":      {"Enter", "Enter", 13, "\r"},
	"tab":        {"Tab", "Tab", 9, ""},
	"escape":     {"Escape", "Escape", 27, ""},
	"esc":        {"Escape", "Escape", 27, ""},
	"backspace":  {"Backspace", "Backspace", 8, ""},
	"delete":     {"Delete", "Delete", 46, ""},
	"space":      {" ", "Space", 32, " "},
	"arrowup":    {"ArrowUp", "ArrowUp", 38, ""},
	"arrowdown":  {"ArrowDown", "ArrowDown", 40, ""},
	"arrowleft":  {"ArrowLeft", "ArrowLeft", 37, ""},
	"arrowright": {"ArrowRight", "ArrowRight", 39, ""},
	"home":       {"Home", "Home", 36, ""},
	"end":        {"End", "End", 35, ""},
	"pageup":     {"PageUp", "PageUp", 33, ""},
	"pagedown":   {"PageDown", "PageDown", 34, ""},
	"insert":     {"Insert", "Insert", 45, ""},
}

// chord is a parsed key combination such as "Control+Shift+a".
type chord struct {
	keyDef
	ctrl, shift, alt, meta bool
}

func (c chord) modifiers() int {
	m := 0
	if c.alt {
		m |= 1
	}
	if c.ctrl {
		m |= 2
	}
	if c.meta {
		m |= 4
	}
	if c.shift {
		m |= 8
	}
	return m
}

func parseChord(spec string) (chord, error) {
	var c chord
	key := spec
	// The key is what follows the last "+" that is not the key itself ("Control++").
	if i := strings.LastIndex(spec[:max(len(spec)-1, 0)], "+"); i >= 0 {
		for _, mod := range strings.Split(spec[:i], "+") {
			switch strings.ToLower(mod) {
			case "ctrl", "control":
				c.ctrl = true
			case "shift":
				c.shift = true
			case "alt":
				c.alt = true
			case "meta", "cmd", "command":
				c.meta = true
			default:
				return c, live.Errorf(live.CodeInvalid, "unknown modifier %q: use Control, Shift, Alt or Meta", mod)
			}
		}
		key = spec[i+1:]
	}
	if def, ok := namedKeys[strings.ToLower(key)]; ok {
		c.keyDef = def
		return c, nil
	}
	r := []rune(key)
	if len(r) != 1 {
		return c, live.Errorf(live.CodeInvalid, "unknown key %q: use a single character or one of Enter, Tab, Escape, Backspace, Delete, Space, Arrow*, Home, End, PageUp, PageDown", key)
	}
	c.keyDef = charKey(r[0])
	if unicode.IsUpper(r[0]) {
		c.shift = true
	}
	return c, nil
}

func charKey(r rune) keyDef {
	d := keyDef{key: string(r), text: string(r)}
	switch {
	case unicode.IsLetter(r) && r < 128:
		d.code, d.vk = "Key"+strings.ToUpper(string(r)), int(unicode.ToUpper(r))
	case unicode.IsDigit(r) && r < 128:
		d.code, d.vk = "Digit"+string(r), int(r)
	default:
		d.vk = int(r)
	}
	return d
}

// withFocus makes the page believe it has focus while input is sent. NUI pages
// run in an off-screen browser that is often not focused, and a page that is
// not focused ignores keyboard input.
func (p *page) withFocus(ctx context.Context, fn func() error) error {
	p.c.call(ctx, "", "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}, nil)
	defer p.c.call(context.WithoutCancel(ctx), "", "Emulation.setFocusEmulationEnabled", map[string]any{"enabled": false}, nil)
	return fn()
}

func (p *page) mouse(ctx context.Context, typ string, x, y float64, button string, clicks, buttons int) error {
	return p.c.call(ctx, "", "Input.dispatchMouseEvent", map[string]any{"type": typ, "x": x, "y": y, "button": button, "clickCount": clicks, "buttons": buttons}, nil)
}

func (p *page) wheel(ctx context.Context, x, y, dx, dy float64) error {
	return p.c.call(ctx, "", "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": x, "y": y, "deltaX": dx, "deltaY": dy}, nil)
}

func (p *page) key(ctx context.Context, c chord) error {
	down := map[string]any{"type": "keyDown", "key": c.key, "code": c.code, "windowsVirtualKeyCode": c.vk, "nativeVirtualKeyCode": c.vk, "modifiers": c.modifiers()}
	// Shortcuts must not type their character, so text is dropped with Control, Alt or Meta.
	if c.text != "" && !c.ctrl && !c.alt && !c.meta {
		down["text"] = c.text
	} else {
		down["type"] = "rawKeyDown"
	}
	if err := p.c.call(ctx, "", "Input.dispatchKeyEvent", down, nil); err != nil {
		return err
	}
	up := map[string]any{"type": "keyUp", "key": c.key, "code": c.code, "windowsVirtualKeyCode": c.vk, "nativeVirtualKeyCode": c.vk, "modifiers": c.modifiers()}
	return p.c.call(ctx, "", "Input.dispatchKeyEvent", up, nil)
}

// pause sleeps unless ctx ends first.
func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
