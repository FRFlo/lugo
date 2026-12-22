package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

// emergencyName is the entry name the game feature uses when the user resumes.
const emergencyName = "game.emergency"

const (
	maxResponseBody = 32 << 20
	pollWait        = 20 * time.Second
	maxBackoff      = 30 * time.Second
	stopGrace       = 2 * time.Second
)

// Install makes Local actions of clients that declare an agent run on that
// agent, merges the agent timelines into env's, and forwards the emergency
// stop. It starts one quiet background reader per remote client.
func Install(env *live.Env) {
	remotes := map[string]*remote{}
	for i := range env.Config.Clients {
		client := &env.Config.Clients[i]
		if client.Agent != nil {
			remotes[client.Name] = &remote{env: env, name: client.Name, config: client.Agent, http: &http.Client{}}
		}
	}
	if len(remotes) == 0 {
		return
	}
	env.Registry.SetForwarder(func(ctx context.Context, action string, args json.RawMessage) (any, bool, error) {
		var fields map[string]json.RawMessage
		if json.Unmarshal(args, &fields) != nil {
			return nil, false, nil
		}
		var name string
		_ = json.Unmarshal(fields["client"], &name)
		client, err := env.Config.Client(name)
		if err != nil || remotes[client.Name] == nil {
			// Local clients and unknown names are the action's own business.
			return nil, false, nil
		}
		// The agent serves its own first client: the name only exists here.
		delete(fields, "client")
		stripped, _ := json.Marshal(fields)
		result, err := remotes[client.Name].call(ctx, action, stripped)
		return result, true, err
	})
	env.Registry.OnStop(func() {
		var wg sync.WaitGroup
		for _, r := range remotes {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), stopGrace)
				defer cancel()
				_, _ = r.post(ctx, "/v1/stop", []byte(`{"reason":"stopped on the main computer"}`))
			}()
		}
		wg.Wait()
	})
	for _, r := range remotes {
		go r.follow()
	}
}

type remote struct {
	env    *live.Env
	name   string
	config *live.RemoteAgentConfig
	http   *http.Client

	mu      sync.Mutex
	token   string
	resumed bool
}

// bearer resolves the token when needed so that a missing secret fails the
// action, not the whole start.
func (r *remote) bearer() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.token == "" {
		token, err := r.config.Token.Resolve()
		if err != nil {
			return "", live.Errorf(live.CodeNotConfigured, "the agent token of client %q cannot be read: %v", r.name, err)
		}
		r.token = token
	}
	return r.token, nil
}

func (r *remote) post(ctx context.Context, path string, body []byte) ([]byte, error) {
	return r.do(ctx, http.MethodPost, path, body)
}

func (r *remote) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	token, err := r.bearer()
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, method, r.config.URL+path, bytes.NewReader(body))
	if err != nil {
		return nil, live.Errorf(live.CodeNotConfigured, "invalid agent url for client %q", r.name)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := r.http.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// The URL error text can include the URL: keep only the host.
		host := r.config.URL
		if u, parseErr := url.Parse(r.config.URL); parseErr == nil {
			host = u.Host
		}
		return nil, live.Errorf(live.CodeUnavailable, "the live agent of client %q at %s is not reachable", r.name, host).
			WithHint("Start 'lugo --live-agent' on that computer, and check the SSH tunnel or the URL.")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBody+1))
	if err != nil || len(data) > maxResponseBody {
		return nil, live.Errorf(live.CodeFailed, "the live agent of client %q sent an unreadable answer", r.name)
	}
	switch response.StatusCode {
	case http.StatusOK:
		return data, nil
	case http.StatusUnauthorized:
		return nil, live.Errorf(live.CodeNotAllowed, "the live agent of client %q refused the token", r.name).
			WithHint("Use the same token on both computers (LUGO_LIVE_AGENT_TOKEN and clients[].agent.token).")
	}
	return nil, live.Errorf(live.CodeFailed, "the live agent of client %q answered HTTP %d", r.name, response.StatusCode)
}

// remoteResult keeps the agent's JSON as is and its screenshot, if any.
type remoteResult struct {
	raw json.RawMessage
	png []byte
}

func (r remoteResult) MarshalJSON() ([]byte, error) { return r.raw, nil }
func (r remoteResult) ImagePNG() ([]byte, error)    { return r.png, nil }

func (r *remote) call(ctx context.Context, action string, args json.RawMessage) (any, error) {
	r.resumeOnce(ctx)
	body, _ := json.Marshal(callRequest{Action: action, Args: args})
	data, err := r.post(ctx, "/v1/call", body)
	if err != nil {
		return nil, err
	}
	var response callResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, live.Errorf(live.CodeFailed, "the live agent of client %q sent an invalid answer", r.name)
	}
	if !response.OK {
		if response.Error == nil {
			return nil, live.Errorf(live.CodeFailed, "the live agent of client %q reported a failure", r.name)
		}
		return nil, response.Error
	}
	if len(response.PNG) > 0 {
		return remoteResult{response.Result, response.PNG}, nil
	}
	return response.Result, nil
}

// resumeOnce starts a new task on the agent the first time this Lugo process
// talks to it. A stop pressed later on the agent reaches this side through the
// timeline and stops the registry here, so it is never resumed behind the
// user's back.
func (r *remote) resumeOnce(ctx context.Context) {
	r.mu.Lock()
	done := r.resumed
	r.resumed = true
	r.mu.Unlock()
	if !done {
		_, _ = r.post(ctx, "/v1/resume", nil)
	}
}

// follow merges the agent timeline into the local one until the Lugo process
// ends. It stays silent while the agent is down.
func (r *remote) follow() {
	ctx := r.env.Context
	var cursor *uint64
	var boot string
	backoff := time.Second
	for ctx.Err() == nil {
		query := "/v1/events"
		if cursor != nil {
			query += "?cursor=" + strconv.FormatUint(*cursor, 10) + "&waitMs=" + strconv.FormatInt(pollWait.Milliseconds(), 10)
		}
		request, cancel := context.WithTimeout(ctx, pollWait+10*time.Second)
		data, err := r.do(request, http.MethodGet, query, nil)
		cancel()
		var page EventsResponse
		if err == nil {
			err = json.Unmarshal(data, &page)
		}
		if err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}
		backoff = time.Second
		if boot != "" && page.Boot != boot {
			// The agent restarted: its sequence numbers start over.
			cursor, boot = nil, page.Boot
			continue
		}
		boot, cursor = page.Boot, &page.Cursor
		for _, entry := range page.Entries {
			r.merge(entry)
		}
	}
}

func (r *remote) merge(entry live.Entry) {
	// Actions are recorded here already, at the registry that admitted them.
	if entry.Kind == live.KindAction {
		return
	}
	// The emergency key is a toggle the user presses on the agent computer, so
	// both of its effects are mirrored here.
	switch {
	case entry.Kind == live.KindInterrupt:
		r.env.Registry.Stop("stopped on the computer of client " + r.name)
	case entry.Kind == live.KindState && entry.Name == emergencyName:
		r.env.Registry.Resume()
	}
	entry.Client = r.name
	r.env.Timeline.Append(entry)
}
