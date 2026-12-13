package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/FRFlo/lugo/live"
)

// pterodactyl drives a Pterodactyl or Pelican panel through its client API.
type pterodactyl struct {
	config *live.PterodactylConfig
	base   string
	client *http.Client

	mu    sync.Mutex
	stats stats
}

type stats struct {
	CPU    float64 `json:"cpu_absolute"`
	Memory int64   `json:"memory_bytes"`
}

func newPterodactyl(config *live.PterodactylConfig) *pterodactyl {
	return &pterodactyl{config: config, base: strings.TrimRight(config.URL, "/"), client: &http.Client{Timeout: 15 * time.Second}}
}

func (p *pterodactyl) name() string { return "pterodactyl" }

func (p *pterodactyl) api(ctx context.Context, method, path string, body any, out any) error {
	var encoded []byte
	if body != nil {
		encoded, _ = json.Marshal(body)
	}
	data, err := p.request(ctx, method, path, "application/json", encoded)
	if err != nil || out == nil {
		return err
	}
	return decodeJSON(data, out)
}

// request sends a raw body, nil for none, and returns the raw answer.
func (p *pterodactyl) request(ctx context.Context, method, path, contentType string, body []byte) ([]byte, error) {
	key, err := p.config.APIKey.Resolve()
	if err != nil {
		return nil, live.Errorf(live.CodeNotConfigured, "server.pterodactyl.apiKey: %v", err)
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.base+"/api/client/servers/"+url.PathEscape(p.config.ServerID)+path, reader)
	if err != nil {
		return nil, live.Errorf(live.CodeInvalid, "invalid panel URL")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, live.Errorf(live.CodeUnavailable, "the panel is not reachable: %v", urlError(err))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, httpFailure("the panel", resp.StatusCode, panelDetail(data))
	}
	return data, nil
}

// urlError drops the URL from a transport error.
func urlError(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}

// panelDetail extracts the first error of {"errors":[{"detail":"..."}]}.
func panelDetail(data []byte) string {
	var body struct {
		Errors []struct {
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	if json.Unmarshal(data, &body) == nil && len(body.Errors) > 0 {
		return body.Errors[0].Detail
	}
	return ""
}

func (p *pterodactyl) info(ctx context.Context) (info, error) {
	var resp struct {
		Attributes struct {
			State     string `json:"current_state"`
			Suspended bool   `json:"is_suspended"`
			Resources struct {
				Uptime int64 `json:"uptime"`
			} `json:"resources"`
		} `json:"attributes"`
	}
	if err := p.api(ctx, http.MethodGet, "/resources", nil, &resp); err != nil {
		return info{}, err
	}
	i := info{State: resp.Attributes.State, Uptime: time.Duration(resp.Attributes.Resources.Uptime) * time.Millisecond}
	if resp.Attributes.Suspended {
		i.Detail = "the server is suspended in the panel"
	}
	p.mu.Lock()
	i.CPU, i.MemoryBytes = p.stats.CPU, p.stats.Memory
	p.mu.Unlock()
	return i, nil
}

func (p *pterodactyl) power(ctx context.Context, signal string) error {
	return p.api(ctx, http.MethodPost, "/power", map[string]string{"signal": signal}, nil)
}

func (p *pterodactyl) command(ctx context.Context, line string) error {
	return p.api(ctx, http.MethodPost, "/command", map[string]string{"command": line}, nil)
}

type wsCredentials struct {
	Data struct {
		Token  string `json:"token"`
		Socket string `json:"socket"`
	} `json:"data"`
}

// origin is what Wings checks against its allowed origins: the panel's.
func (p *pterodactyl) origin() string {
	u, err := url.Parse(p.base)
	if err != nil {
		return p.base
	}
	return u.Scheme + "://" + u.Host
}

func (p *pterodactyl) stream(ctx context.Context, sink sink) {
	backoff := newBackoff()
	for ctx.Err() == nil {
		connected, err := p.session(ctx, sink)
		if connected {
			backoff.reset()
		}
		if err != nil && ctx.Err() == nil && live.AsError(err).Code == live.CodeNotAllowed {
			// A refused key will not heal by itself: retry slowly.
			backoff.floor(time.Minute)
		}
		if sleep(ctx, backoff.next()) != nil {
			return
		}
	}
}

// session runs one websocket connection until it fails.
func (p *pterodactyl) session(ctx context.Context, sink sink) (connected bool, err error) {
	var creds wsCredentials
	if err := p.api(ctx, http.MethodGet, "/websocket", nil, &creds); err != nil {
		return false, err
	}
	conn, _, err := websocket.Dial(ctx, creds.Data.Socket, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {p.origin()}}})
	if err != nil {
		return false, err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)
	send := func(event string, args ...string) error {
		data, _ := json.Marshal(map[string]any{"event": event, "args": args})
		return conn.Write(ctx, websocket.MessageText, data)
	}
	if err := send("auth", creds.Data.Token); err != nil {
		return false, err
	}
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return connected, err
		}
		var msg struct {
			Event string   `json:"event"`
			Args  []string `json:"args"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		arg := ""
		if len(msg.Args) > 0 {
			arg = msg.Args[0]
		}
		switch msg.Event {
		case "auth success":
			connected = true
		case "token expiring":
			// The token lives a few minutes: renew it on the open connection.
			var renewed wsCredentials
			if err := p.api(ctx, http.MethodGet, "/websocket", nil, &renewed); err != nil {
				return connected, err
			}
			if err := send("auth", renewed.Data.Token); err != nil {
				return connected, err
			}
		case "token expired", "jwt error":
			return connected, live.Errorf(live.CodeUnavailable, "the console token was refused")
		case "console output":
			sink.line(arg + "\n")
		case "status":
			sink.state(arg)
		case "stats":
			var s stats
			if json.Unmarshal([]byte(arg), &s) == nil {
				p.mu.Lock()
				p.stats = s
				p.mu.Unlock()
			}
		}
	}
}
