package game

import (
	"strconv"
	"strings"

	"github.com/FRFlo/lugo/live"
)

// key is a physical key (a scan code, so the name never depends on the
// keyboard layout) or a mouse button.
type key struct {
	name   string
	scan   uint16
	ext    bool
	button int
}

func (k key) event(up bool) inputEvent {
	if k.button != 0 {
		return inputEvent{Kind: evButton, Button: k.button, Up: up}
	}
	return inputEvent{Kind: evKey, Scan: k.scan, Extended: k.ext, Up: up}
}

var keyTable = buildKeys()

func buildKeys() map[string]key {
	keys := map[string]key{}
	add := func(name string, scan uint16, ext bool) { keys[name] = key{name: name, scan: scan, ext: ext} }
	for i, r := range "1234567890" {
		add(string(r), 0x02+uint16(i), false)
	}
	for base, row := range map[uint16]string{0x10: "QWERTYUIOP", 0x1E: "ASDFGHJKL", 0x2C: "ZXCVBNM"} {
		for i, r := range row {
			add(string(r), base+uint16(i), false)
		}
	}
	for i := 0; i < 10; i++ {
		add("F"+strconv.Itoa(i+1), 0x3B+uint16(i), false)
	}
	add("F11", 0x57, false)
	add("F12", 0x58, false)
	for name, scan := range map[string]uint16{
		"ESC": 0x01, "MINUS": 0x0C, "EQUALS": 0x0D, "BACKSPACE": 0x0E, "TAB": 0x0F,
		"LBRACKET": 0x1A, "RBRACKET": 0x1B, "ENTER": 0x1C, "LCTRL": 0x1D,
		"SEMICOLON": 0x27, "APOSTROPHE": 0x28, "GRAVE": 0x29, "LSHIFT": 0x2A, "BACKSLASH": 0x2B,
		"COMMA": 0x33, "PERIOD": 0x34, "SLASH": 0x35, "RSHIFT": 0x36, "LALT": 0x38,
		"SPACE": 0x39, "CAPSLOCK": 0x3A,
		"NUMLOCK": 0x45, "SCROLLLOCK": 0x46, "NUMMULTIPLY": 0x37, "NUMSUBTRACT": 0x4A, "NUMADD": 0x4E, "NUMDECIMAL": 0x53,
		"NUM7": 0x47, "NUM8": 0x48, "NUM9": 0x49, "NUM4": 0x4B, "NUM5": 0x4C, "NUM6": 0x4D,
		"NUM1": 0x4F, "NUM2": 0x50, "NUM3": 0x51, "NUM0": 0x52,
	} {
		add(name, scan, false)
	}
	for name, scan := range map[string]uint16{
		"NUMENTER": 0x1C, "RCTRL": 0x1D, "NUMDIVIDE": 0x35, "RALT": 0x38,
		"HOME": 0x47, "UP": 0x48, "PAGEUP": 0x49, "LEFT": 0x4B, "RIGHT": 0x4D,
		"END": 0x4F, "DOWN": 0x50, "PAGEDOWN": 0x51, "INSERT": 0x52, "DELETE": 0x53,
	} {
		add(name, scan, true)
	}
	for i := 1; i <= 5; i++ {
		name := "MOUSE" + strconv.Itoa(i)
		keys[name] = key{name: name, button: i}
	}
	return keys
}

var keyAliases = map[string]string{
	"ESCAPE": "ESC", "RETURN": "ENTER", "DEL": "DELETE", "INS": "INSERT", "PGUP": "PAGEUP", "PGDN": "PAGEDOWN",
	"CTRL": "LCTRL", "CONTROL": "LCTRL", "SHIFT": "LSHIFT", "ALT": "LALT", "BKSP": "BACKSPACE",
	"LEFTCLICK": "MOUSE1", "RIGHTCLICK": "MOUSE2", "MIDDLECLICK": "MOUSE3",
}

// The Windows key opens the shell and leaves the game: never injected.
var windowsKeys = map[string]bool{"WIN": true, "LWIN": true, "RWIN": true, "WINDOWS": true, "META": true, "SUPER": true, "CMD": true, "APPS": true}

// parseCombo reads "CTRL+SHIFT+A" into keys in press order.
func parseCombo(spec string) ([]key, error) {
	var keys []key
	for _, part := range strings.Split(spec, "+") {
		name := strings.ToUpper(strings.TrimSpace(part))
		if windowsKeys[name] {
			return nil, live.Errorf(live.CodeNotAllowed, "the Windows key is never sent: it would leave the game")
		}
		if alias, ok := keyAliases[name]; ok {
			name = alias
		}
		k, ok := keyTable[name]
		if !ok {
			return nil, live.Errorf(live.CodeInvalid, "unknown key %q in %q (use names such as W, E, F1, ESC, LSHIFT, UP, SPACE, MOUSE1)", part, spec)
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 || len(keys) > 4 {
		return nil, live.Errorf(live.CodeInvalid, "a combination holds one to four keys, got %q", spec)
	}
	return keys, nil
}

// checkCombo refuses combinations that would act on Windows instead of the game
// or fire the user's emergency stop. down lists the keys already held.
func checkCombo(down map[string]bool, next key) error {
	has := func(names ...string) bool {
		for _, n := range names {
			if down[n] {
				return true
			}
		}
		return false
	}
	alt, ctrl := has("LALT", "RALT"), has("LCTRL", "RCTRL")
	switch {
	case alt && (next.name == "F4" || next.name == "TAB" || next.name == "ESC"):
		return live.Errorf(live.CodeNotAllowed, "ALT+%s is refused: it would close or leave the game", next.name)
	case ctrl && next.name == "ESC", ctrl && has("LSHIFT", "RSHIFT") && next.name == "ESC":
		return live.Errorf(live.CodeNotAllowed, "CTRL+ESC is refused: it opens the Windows menu or task manager")
	case ctrl && alt && (next.name == "F12" || next.name == "DELETE"):
		return live.Errorf(live.CodeNotAllowed, "CTRL+ALT+%s is reserved for the emergency stop and the system", next.name)
	case next.name == "LALT" && has("F4", "TAB"), next.name == "RALT" && has("F4", "TAB"):
		return live.Errorf(live.CodeNotAllowed, "ALT+F4 and ALT+TAB are refused")
	}
	return nil
}
