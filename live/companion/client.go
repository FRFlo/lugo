package companion

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	maxResponse    = 8 << 20
	resourceName   = "lugo_companion"
	defaultTimeout = 30 * time.Second
)

// Client talks to the lugo_companion resource. It implements live.Caller.
type Client struct {
	env  *live.Env
	http *http.Client

	mu    sync.Mutex
	token string
}

var _ live.Caller = (*Client)(nil)

// New returns a client that resolves its token and endpoint lazily, so it can
// be created before the server exists.
func New(env *live.Env) *Client {
	transport := &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second}
	return &Client{env: env, http: &http.Client{
		Transport: transport,
		// A redirect would carry the token somewhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) baseURL() (string, error) {
	if c.env.Config == nil || c.env.Config.Companion.URL == "" {
		return "", live.Errorf(live.CodeNotConfigured, "companion.url is not set in the live configuration").
			WithHint("It is only optional for a server on this computer. For a remote one, the server console command web_baseUrl shows its HTTPS address: use https://<that address>/lugo_companion, or an SSH tunnel.")
	}
	return c.env.Config.Companion.URL, nil
}

func (c *Client) bearer() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" {
		return c.token, nil
	}
	token, err := c.env.Config.Companion.Token.Resolve()
	if err != nil {
		return "", live.Errorf(live.CodeNotConfigured, "companion token: %v", err).WithHint("Set companion.token in the live configuration to an environment variable or a file holding the same value as lugo_token in server.cfg.")
	}
	c.token = token
	return token, nil
}

// identifier maps a declared client name to its FiveM identifier.
func (c *Client) identifier(name string) (string, error) {
	if c.env.Config == nil {
		return "", live.Errorf(live.CodeNotConfigured, "no live configuration")
	}
	client, err := c.env.Config.Client(name)
	if err != nil {
		return "", err
	}
	return client.Identifier, nil
}

// Server calls a method that runs on the server.
func (c *Client) Server(ctx context.Context, method string, params, out any) error {
	return c.call(ctx, "", method, params, out)
}

// Client calls a method that runs on a declared client. An empty name is the
// first declared client.
func (c *Client) Client(ctx context.Context, client, method string, params, out any) error {
	identifier, err := c.identifier(client)
	if err != nil {
		return err
	}
	return c.call(ctx, identifier, method, params, out)
}

type callRequest struct {
	ID        string `json:"id"`
	Method    string `json:"method"`
	Client    string `json:"client,omitempty"`
	Params    any    `json:"params"`
	TimeoutMs int64  `json:"timeoutMs"`
}

type callResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *live.Error     `json:"error"`
}

func (c *Client) call(ctx context.Context, identifier, method string, params, out any) error {
	base, err := c.baseURL()
	if err != nil {
		return err
	}
	token, err := c.bearer()
	if err != nil {
		return err
	}
	if params == nil {
		params = map[string]any{}
	}
	timeout := defaultTimeout
	if deadline, ok := ctx.Deadline(); ok {
		// Leave room for the answer to travel back.
		timeout = max(time.Until(deadline)-500*time.Millisecond, 200*time.Millisecond)
	}
	var id [8]byte
	_, _ = rand.Read(id[:])
	body, err := json.Marshal(callRequest{ID: hex.EncodeToString(id[:]), Method: method, Client: identifier, Params: params, TimeoutMs: timeout.Milliseconds()})
	if err != nil {
		return live.Errorf(live.CodeInvalid, "arguments cannot be encoded: %v", err)
	}
	started := time.Now()
	data, err := c.do(ctx, http.MethodPost, base+"/v1/call", token, body)
	if errors.Is(err, context.DeadlineExceeded) {
		// A slow method is answered by the companion itself before this.
		return live.Errorf(live.CodeTimeout, "the companion gave no answer within %s", time.Since(started).Round(time.Second)).
			WithHint("Resources answer from the server's main thread, unlike the endpoint server.status checks: it is probably busy starting resources or stuck in a script loop without Wait. Read server.logs, then try companion.status again later.")
	}
	if err != nil {
		return err
	}
	var response callResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return live.Errorf(live.CodeFailed, "the companion sent an unreadable answer: %v", err)
	}
	if !response.OK {
		if response.Error == nil {
			return live.Errorf(live.CodeFailed, "the companion reported an error without details")
		}
		return response.Error
	}
	return decodeResult(response.Result, out)
}

// decodeResult tolerates the Lua side writing an empty object as [].
func decodeResult(raw json.RawMessage, out any) error {
	if out == nil {
		return nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("[]")) {
		raw = json.RawMessage("{}")
		if err := json.Unmarshal(raw, out); err == nil {
			return nil
		}
		raw = json.RawMessage("[]")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return live.Errorf(live.CodeFailed, "unexpected companion result: %v", err)
	}
	return nil
}

// errThrottled is FXServer's own limit, 10 requests per second and per address.
// The request never reached the resource, so repeating it is always safe.
var errThrottled = live.Errorf(live.CodeUnavailable, "the server limits HTTP requests from this address").
	WithHint("Slow down, or raise rateLimiter_http_lugo_companion_rate and _burst in server.cfg.")

// do repeats a request refused by FXServer's rate limit until ctx ends.
func (c *Client) do(ctx context.Context, method, target, token string, body []byte) ([]byte, error) {
	for attempt := 1; ; attempt++ {
		data, err := c.doOnce(ctx, method, target, token, body)
		if !errors.Is(err, errThrottled) || attempt == 10 {
			return data, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// doOnce performs one authenticated request and maps transport and HTTP
// failures to errors an agent can act on.
func (c *Client) doOnce(ctx context.Context, method, target, token string, body []byte) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, live.Errorf(live.CodeNotConfigured, "invalid companion url: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, c.transportError(ctx, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponse))
	if err != nil {
		return nil, c.transportError(ctx, err)
	}
	if response.StatusCode == http.StatusOK && response.Header.Get("X-Lugo-Companion") != "" {
		return data, nil
	}
	return nil, statusError(response, data)
}

func (c *Client) transportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Timeout() {
		return live.Errorf(live.CodeTimeout, "the companion did not answer in time")
	}
	return live.Errorf(live.CodeUnavailable, "cannot reach the companion: %s", sanitize(err)).
		WithHint("The server may be stopped or restarting, or companion.url / server.address is wrong. Start the server (server.start) and retry.")
}

// sanitize keeps the reason of a network error without any URL it may embed.
func sanitize(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return err.Error()
}

func statusError(response *http.Response, data []byte) error {
	ours := response.Header.Get("X-Lugo-Companion") != ""
	switch {
	case response.StatusCode == http.StatusUnauthorized && ours:
		return live.Errorf(live.CodeNotAllowed, "the companion refused the token").
			WithHint("companion.token must hold exactly the value of the convar lugo_token in server.cfg (set, not setr).")
	case response.StatusCode == http.StatusTooManyRequests && !ours:
		return errThrottled
	case response.StatusCode == http.StatusTooManyRequests:
		return live.Errorf(live.CodeUnavailable, "the companion is rate limiting this address after failed attempts").
			WithHint("Wait a minute, and fix the token first if it is wrong.")
	case response.StatusCode == http.StatusServiceUnavailable && ours:
		return live.Errorf(live.CodeNotConfigured, "the companion runs but lugo_token is missing or shorter than 32 characters").
			WithHint("Add set lugo_token \"<at least 32 characters>\" to server.cfg before ensure lugo_companion, and restart the resource.")
	case response.StatusCode == http.StatusNotFound && !ours:
		return live.Errorf(live.CodeNotFound, "the server answers but the resource %s is not running", resourceName).
			WithHint("Call companion.install, add the returned lines to server.cfg, then ensure lugo_companion on the server.")
	case response.StatusCode >= 300 && response.StatusCode < 400:
		return live.Errorf(live.CodeUnavailable, "the companion url redirects (HTTP %d); redirects are never followed because they would carry the token", response.StatusCode)
	}
	detail := strings.TrimSpace(string(data[:min(len(data), 200)]))
	if !ours {
		detail = ""
	}
	return live.Errorf(live.CodeFailed, "unexpected companion answer: HTTP %d %s", response.StatusCode, detail)
}
