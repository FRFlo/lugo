package game

import (
	"errors"
	"strings"
	"testing"

	"github.com/FRFlo/lugo/live"
)

func TestHotkeyStopsThenResumes(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	if !r.m.emergency.status().Registered {
		t.Fatal("hotkey not registered")
	}
	if _, err := r.call(t, "game.key", `{"keys":"W"}`); err != nil {
		t.Fatal(err)
	}
	r.keys.press()
	if stopped := r.env.Registry.Usage().Stopped; !strings.Contains(stopped, "Ctrl+Alt+F12") {
		t.Fatalf("first press: stopped = %q", stopped)
	}
	if _, err := r.call(t, "game.key", `{"keys":"W"}`); code(err) != live.CodeStopped {
		t.Fatalf("input while stopped: %v", err)
	}
	// Reading stays possible while stopped.
	if _, err := r.call(t, "game.status", `{}`); err != nil {
		t.Fatal(err)
	}
	r.keys.press()
	if stopped := r.env.Registry.Usage().Stopped; stopped != "" {
		t.Fatalf("second press: stopped = %q", stopped)
	}
	if _, err := r.call(t, "game.key", `{"keys":"W"}`); err != nil {
		t.Fatalf("input after resume: %v", err)
	}
	resumed, _, _ := r.env.Timeline.Since(0, func(e live.Entry) bool { return e.Kind == live.KindState && strings.Contains(e.Text, "resumed") }, 0)
	if len(resumed) != 1 {
		t.Fatalf("timeline lacks the resume: %+v", resumed)
	}
}

func TestHotkeyFailureIsRecordedAndExposed(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	e := &emergency{registry: r.env.Registry, timeline: r.env.Timeline}
	e.start(r.env.Context, &fakeHotkeys{err: errors.New("hotkey already registered by another program")})
	status := e.status()
	if status.Registered || !strings.Contains(status.Error, "already registered") {
		t.Fatalf("status = %+v", status)
	}
	if err := e.allowInput(); code(err) != live.CodeNotAllowed {
		t.Fatalf("allowInput = %v", err)
	}
}
