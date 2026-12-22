package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

// Process states shared by every provider.
const (
	stateOffline  = "offline"
	stateStarting = "starting"
	stateRunning  = "running"
	stateStopping = "stopping"
)

// info is what a provider knows about the FXServer process.
type info struct {
	State string `json:"state"`
	// Uptime is zero when the provider does not report it.
	Uptime    time.Duration `json:"-"`
	UptimeSec int64         `json:"uptimeSec,omitempty"`
	Detail    string        `json:"detail,omitempty"`
	// Exited is how the last process ended, only known for a local process.
	Exited string `json:"exited,omitempty"`
	// CPU (percent) and MemoryBytes come from the last stats the panel pushed.
	CPU         float64 `json:"cpu,omitempty"`
	MemoryBytes int64   `json:"memoryBytes,omitempty"`
}

// provider controls the FXServer process. Implementations hold their own
// credentials and sessions, and never put them in errors.
type provider interface {
	name() string
	info(ctx context.Context) (info, error)
	// power takes "start", "stop", "restart" or "kill" and returns once the
	// provider accepted the order, not once the server answers.
	power(ctx context.Context, signal string) error
	// command sends one console line.
	command(ctx context.Context, line string) error
	// stream delivers console output and provider state changes until ctx
	// ends, reconnecting with a capped backoff and staying quiet while the
	// target is down.
	stream(ctx context.Context, sink sink)
}

// sink receives what a provider observes.
type sink struct {
	// line is raw console text, possibly several lines or a partial one.
	line func(text string)
	// state records a process state change.
	state func(text string)
}

func newProvider(env *live.Env) provider {
	c := env.Config.Server
	switch c.Provider {
	case "pterodactyl":
		return newPterodactyl(c.Pterodactyl)
	case "txadmin":
		return newTxAdmin(c.TxAdmin)
	case "process":
		return newProcess(c.Process)
	}
	return nil
}

func withInfo(i info) info {
	i.UptimeSec = int64(i.Uptime / time.Second)
	return i
}

// httpFailure maps an HTTP status of a control panel to a stable error.
func httpFailure(service string, status int, detail string) *live.Error {
	detail = strings.TrimSpace(detail)
	if len(detail) > 300 {
		detail = detail[:300]
	}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return live.Errorf(live.CodeNotAllowed, "%s refused the credentials or the permission (HTTP %d) %s", service, status, detail).
			WithHint("Check the account or API key and its permissions, then update the live configuration. Do not retry.")
	case status == http.StatusNotFound:
		return live.Errorf(live.CodeNotFound, "%s answered HTTP 404 %s", service, detail).WithHint("Check the URL and server identifier in the live configuration.")
	case status == http.StatusTooManyRequests:
		return live.Errorf(live.CodeUnavailable, "%s is rate limiting requests (HTTP 429)", service).WithHint("Wait a few minutes before trying again.")
	case status >= 500:
		return live.Errorf(live.CodeUnavailable, "%s answered HTTP %d %s", service, status, detail)
	}
	return live.Errorf(live.CodeFailed, "%s answered HTTP %d %s", service, status, detail)
}

func decodeJSON(data []byte, out any) error {
	if err := json.Unmarshal(data, out); err != nil {
		return live.Errorf(live.CodeFailed, "unexpected answer from the control panel")
	}
	return nil
}
