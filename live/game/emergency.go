package game

import (
	"context"
	"sync"

	"github.com/FRFlo/lugo/live"
)

const hotkeyName = "Ctrl+Alt+F12"

// emergency is the user's way to stop the agent from the keyboard while the
// agent owns the keyboard: one press stops, the next resumes.
type emergency struct {
	registry *live.Registry
	timeline *live.Timeline
	mu       sync.Mutex
	ready    bool
	failure  string
}

func (e *emergency) start(ctx context.Context, keys hotkeys) {
	err := keys.Listen(ctx, e.pressed)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err == nil {
		e.ready = true
		return
	}
	e.failure = err.Error()
	e.timeline.Append(live.Entry{Source: live.SourceAgent, Kind: live.KindError, Name: "game.emergency",
		Text: "the emergency stop " + hotkeyName + " could not be registered, so keyboard and mouse control is refused: " + e.failure})
}

func (e *emergency) pressed() {
	if e.registry.Usage().Stopped == "" {
		e.registry.Stop("emergency stop: " + hotkeyName + " pressed")
		return
	}
	e.registry.Resume()
	e.timeline.Append(live.Entry{Source: live.SourceAgent, Kind: live.KindState, Name: "game.emergency", Text: hotkeyName + " pressed again: live control resumed"})
}

type emergencyStatus struct {
	Hotkey     string `json:"hotkey"`
	Registered bool   `json:"registered"`
	Error      string `json:"error,omitempty"`
}

func (e *emergency) status() emergencyStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return emergencyStatus{Hotkey: hotkeyName, Registered: e.ready, Error: e.failure}
}

// allowInput refuses keyboard and mouse control without a working emergency stop.
func (e *emergency) allowInput() error {
	if status := e.status(); !status.Registered {
		reason := status.Error
		if reason == "" {
			reason = "no local client is configured"
		}
		return live.Errorf(live.CodeNotAllowed, "keyboard and mouse control needs the emergency stop %s, which is not available: %s", hotkeyName, reason)
	}
	return nil
}
