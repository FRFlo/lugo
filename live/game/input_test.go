package game

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

func names(events []injected) []string {
	var out []string
	for _, e := range events {
		name := "?"
		for _, k := range keyTable {
			if e.ev.Kind == evKey && k.button == 0 && k.scan == e.ev.Scan && k.ext == e.ev.Extended {
				name = k.name
			}
			if e.ev.Kind == evButton && k.button == e.ev.Button {
				name = k.name
			}
		}
		if e.ev.Up {
			name += "-up"
		}
		out = append(out, name)
	}
	return out
}

func code(err error) string { return live.AsError(err).Code }

func TestKeyComboPressesInOrderAndReleasesInReverse(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	if _, err := r.call(t, "game.key", `{"keys":"ctrl+shift+a"}`); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(names(r.in.events()), " ")
	if want := "LCTRL LSHIFT A A-up LSHIFT-up LCTRL-up"; got != want {
		t.Fatalf("events = %s, want %s", got, want)
	}
	for _, e := range r.in.events() {
		if !e.gameFront {
			t.Fatalf("event %+v was sent while the game was not in front", e)
		}
	}
}

func TestKeyUsesScanCodesWithExtendedFlag(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	if _, err := r.call(t, "game.key", `{"sequence":[{"keys":"UP"},{"keys":"W"},{"keys":"MOUSE1"}]}`); err != nil {
		t.Fatal(err)
	}
	ev := r.in.events()
	if !(ev[0].ev.Scan == 0x48 && ev[0].ev.Extended) || !(ev[2].ev.Scan == 0x11 && !ev[2].ev.Extended) || ev[4].ev.Kind != evButton || ev[4].ev.Button != 1 {
		t.Fatalf("events = %+v", ev)
	}
}

func TestFocusLostMidSequenceReleasesEverything(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	// Shift and W are down; then the user clicks on another application.
	r.in.hook = func(n int, _ inputEvent) {
		if n == 2 {
			r.sys.setForeground(notepadWin)
		}
	}
	_, err := r.call(t, "game.key", `{"sequence":[{"keys":"LSHIFT","mode":"down"},{"keys":"W","durationMs":100},{"keys":"E"}]}`)
	if code(err) != live.CodeUnavailable || !strings.Contains(err.Error(), "lost the focus") {
		t.Fatalf("err = %v", err)
	}
	events := r.in.events()
	if got, want := strings.Join(names(events), " "), "LSHIFT W W-up LSHIFT-up"; got != want {
		t.Fatalf("events = %s, want %s", got, want)
	}
	for _, e := range events {
		if !e.ev.Up && !e.gameFront {
			t.Fatalf("a press reached another application: %+v", e)
		}
	}
	if held := r.target().input.heldNames(); len(held) != 0 {
		t.Fatalf("still held: %v", held)
	}
}

func TestDownKeysStayHeldUntilUpAndEmergencyStopReleases(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.m.releaseOnStop()
	if _, err := r.call(t, "game.key", `{"keys":"W","mode":"down"}`); err != nil {
		t.Fatal(err)
	}
	if held := r.target().input.heldNames(); len(held) != 1 || held[0] != "W" {
		t.Fatalf("held = %v", held)
	}
	r.env.Registry.Stop("test")
	if held := r.target().input.heldNames(); len(held) != 0 {
		t.Fatalf("held after stop = %v", held)
	}
	if last := r.in.events()[len(r.in.events())-1]; !last.ev.Up {
		t.Fatalf("last event = %+v", last)
	}
	if _, err := r.call(t, "game.key", `{"keys":"W"}`); code(err) != live.CodeStopped {
		t.Fatalf("input after stop: %v", err)
	}
}

func TestWatcherReleasesKeysWhenGameLosesFocusOrExits(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	in := r.target().input
	in.tick = 5 * time.Millisecond
	if _, err := r.call(t, "game.key", `{"keys":"W","mode":"down"}`); err != nil {
		t.Fatal(err)
	}
	r.sys.setForeground(notepadWin)
	deadline := time.Now().Add(2 * time.Second)
	for len(in.heldNames()) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("key still held after the focus moved")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if last := r.in.events()[len(r.in.events())-1]; !last.ev.Up {
		t.Fatalf("last event = %+v", last)
	}
}

func TestHeldKeysExpire(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	in := r.target().input
	in.tick, in.maxHold = 5*time.Millisecond, 20*time.Millisecond
	if _, err := r.call(t, "game.key", `{"keys":"W","mode":"down"}`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if held := in.heldNames(); len(held) != 0 {
		t.Fatalf("held = %v", held)
	}
}

func TestCancelledSequenceReleases(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	_, err := r.env.Registry.Call(ctx, "game.key", []byte(`{"keys":"W","durationMs":5000}`))
	if code(err) != live.CodeTimeout {
		t.Fatalf("err = %v", err)
	}
	if got := strings.Join(names(r.in.events()), " "); got != "W W-up" {
		t.Fatalf("events = %s", got)
	}
}

func TestRefusedKeys(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	for name, args := range map[string]string{
		"windows key":      `{"keys":"LWIN"}`,
		"win combo":        `{"keys":"WIN+E"}`,
		"alt f4":           `{"keys":"ALT+F4"}`,
		"alt tab":          `{"keys":"alt+tab"}`,
		"alt f4 sequence":  `{"sequence":[{"keys":"RALT","mode":"down"},{"keys":"F4"}]}`,
		"ctrl esc":         `{"keys":"CTRL+ESC"}`,
		"emergency hotkey": `{"keys":"CTRL+ALT+F12"}`,
	} {
		if _, err := r.call(t, "game.key", args); code(err) != live.CodeNotAllowed {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for name, args := range map[string]string{
		"unknown key":   `{"keys":"BANANA"}`,
		"empty":         `{}`,
		"bad mode":      `{"keys":"W","mode":"hold"}`,
		"too long":      `{"keys":"W","durationMs":999999}`,
		"both":          `{"keys":"W","sequence":[{"keys":"E"}]}`,
		"unknown field": `{"keys":"W","force":true}`,
	} {
		if _, err := r.call(t, "game.key", args); code(err) != live.CodeInvalid {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for _, e := range r.in.events() {
		if !e.ev.Up && e.ev.Scan != 0x38 && e.ev.Scan != 0x1D {
			t.Errorf("a refused key was sent: %+v", e)
		}
	}
}

func TestTypeSendsUnicodeUnits(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	if _, err := r.call(t, "game.type", `{"text":"é😀","delayMs":0}`); err != nil {
		t.Fatal(err)
	}
	var units []uint16
	for _, e := range r.in.events() {
		if e.ev.Kind == evChar && !e.ev.Up {
			units = append(units, e.ev.Char)
		}
	}
	if len(units) != 3 || units[0] != 0xE9 || units[1] != 0xD83D || units[2] != 0xDE00 {
		t.Fatalf("units = %x", units)
	}
	if _, err := r.call(t, "game.type", `{"text":"a\nb"}`); code(err) != live.CodeInvalid {
		t.Fatalf("newline: %v", err)
	}
}

func TestTypeStopsWhenFocusIsLost(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.in.hook = func(n int, _ inputEvent) {
		if n == 2 {
			r.sys.setForeground(notepadWin)
		}
	}
	if _, err := r.call(t, "game.type", `{"text":"hello","delayMs":0}`); code(err) != live.CodeUnavailable {
		t.Fatalf("err = %v", err)
	}
	if n := len(r.in.events()); n != 2 {
		t.Fatalf("%d events were sent, want 2", n)
	}
}

func TestMouseMapsClientAreaToScreen(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	if _, err := r.call(t, "game.mouse", `{"action":"click","x":5,"y":7,"button":"right","clicks":2}`); err != nil {
		t.Fatal(err)
	}
	ev := r.in.events()
	if ev[0].ev.Kind != evMouseTo || ev[0].ev.X != 15 || ev[0].ev.Y != 27 {
		t.Fatalf("first event = %+v", ev[0])
	}
	if got := strings.Join(names(ev[1:]), " "); got != "MOUSE2 MOUSE2-up MOUSE2 MOUSE2-up" {
		t.Fatalf("buttons = %s", got)
	}
	if _, err := r.call(t, "game.mouse", `{"action":"move","x":500,"y":1}`); code(err) != live.CodeInvalid {
		t.Fatalf("outside the client area: %v", err)
	}
	if _, err := r.call(t, "game.mouse", `{"action":"move","dx":30,"dy":-4}`); err != nil {
		t.Fatal(err)
	}
	if last := r.in.events()[len(r.in.events())-1].ev; last.Kind != evMouseMove || last.X != 30 || last.Y != -4 {
		t.Fatalf("relative move = %+v", last)
	}
	if _, err := r.call(t, "game.mouse", `{"action":"wheel","delta":-3}`); err != nil {
		t.Fatal(err)
	}
}

func TestMouseDragReleasesTheButtonOnFocusLoss(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.in.hook = func(n int, ev inputEvent) {
		if ev.Kind == evMouseTo && n > 3 {
			r.sys.setForeground(notepadWin)
		}
	}
	_, err := r.call(t, "game.mouse", `{"action":"drag","x":1,"y":1,"toX":100,"toY":50,"durationMs":40}`)
	if code(err) != live.CodeUnavailable {
		t.Fatalf("err = %v", err)
	}
	events := r.in.events()
	if last := events[len(events)-1]; last.ev.Kind != evButton || !last.ev.Up {
		t.Fatalf("the button was not released: %+v", last)
	}
}

func TestInputRefusedWithoutEmergencyStop(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	r.m.emergency = &emergency{registry: r.env.Registry, timeline: r.env.Timeline}
	r.m.emergency.start(context.Background(), &fakeHotkeys{err: context.DeadlineExceeded})
	for _, call := range [][2]string{{"game.key", `{"keys":"W"}`}, {"game.type", `{"text":"a"}`}, {"game.mouse", `{"action":"wheel","delta":1}`}} {
		if _, err := r.call(t, call[0], call[1]); code(err) != live.CodeNotAllowed || !strings.Contains(err.Error(), "Ctrl+Alt+F12") {
			t.Errorf("%s: err = %v", call[0], err)
		}
	}
	if len(r.in.events()) != 0 {
		t.Fatal("input was sent without an emergency stop")
	}
	entries, _, _ := r.env.Timeline.Since(0, func(e live.Entry) bool { return e.Kind == live.KindError }, 0)
	if len(entries) != 1 || !strings.Contains(entries[0].Text, "could not be registered") {
		t.Fatalf("timeline = %+v", entries)
	}
	status, err := r.call(t, "game.status", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if es := status.(statusResult).Emergency; es.Registered || es.Error == "" {
		t.Fatalf("status = %+v", es)
	}
}
