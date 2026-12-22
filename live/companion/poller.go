package companion

import (
	"context"
	"encoding/json"

	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	pollWaitMs     = 20000
	minBackoff     = time.Second
	maxBackoff     = 15 * time.Second
	busyPollPacing = 250 * time.Millisecond // the server rate limits an address
)

type wireEntry struct {
	At       int64           `json:"at"`
	Source   string          `json:"source"`
	Kind     string          `json:"kind"`
	Client   string          `json:"client"`
	Resource string          `json:"resource"`
	Name     string          `json:"name"`
	Text     string          `json:"text"`
	File     string          `json:"file"`
	Line     int             `json:"line"`
	Data     json.RawMessage `json:"data"`
}

type pollResponse struct {
	Cursor  uint64      `json:"cursor"`
	Boot    string      `json:"boot"`
	Dropped bool        `json:"dropped"`
	Entries []wireEntry `json:"entries"`
}

type poller struct {
	c      *Client
	cursor uint64
	boot   string
	up     bool
}

// start runs the event reader until ctx ends. It stays quiet while the server
// is down and reconnects with a capped backoff.
func (p *poller) run(ctx context.Context) {
	backoff := minBackoff
	for ctx.Err() == nil {
		busy, err := p.pollOnce(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			if p.up {
				p.up = false
				p.state("the companion is not reachable any more")
			}
			if !sleep(ctx, backoff) {
				return
			}
			backoff = min(backoff*2, maxBackoff)
		default:
			backoff = minBackoff
			if busy && !sleep(ctx, busyPollPacing) {
				return
			}
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (p *poller) state(text string) {
	p.c.env.Timeline.Append(live.Entry{Source: live.SourceServer, Kind: live.KindState, Resource: resourceName, Text: text})
}

func (p *poller) pollOnce(ctx context.Context) (busy bool, err error) {
	base, err := p.c.baseURL()
	if err != nil {
		return false, err
	}
	token, err := p.c.bearer()
	if err != nil {
		return false, err
	}
	console := "1"
	if p.c.env.Config.Server.Provider != "" {
		console = "0" // the provider already streams the console
	}
	query := url.Values{"cursor": {strconv.FormatUint(p.cursor, 10)}, "waitMs": {strconv.Itoa(pollWaitMs)}, "console": {console}}
	requestCtx, cancel := context.WithTimeout(ctx, pollWaitMs*time.Millisecond+10*time.Second)
	defer cancel()
	data, err := p.c.do(requestCtx, http.MethodGet, base+"/v1/events?"+query.Encode(), token, nil)
	if err != nil {
		return false, err
	}
	var response pollResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return false, err
	}
	if !p.up {
		p.up = true
		p.state("the companion is reachable")
	}
	if p.boot != response.Boot {
		first := p.boot == ""
		p.boot, p.cursor = response.Boot, 0
		if !first {
			p.state("the companion restarted")
			return true, nil // cursors of the previous boot mean nothing: read again from the start
		}
	}
	if response.Dropped {
		p.state("some companion events were lost before they could be read")
	}
	for _, entry := range response.Entries {
		p.append(entry)
	}
	p.cursor = max(p.cursor, response.Cursor)
	return len(response.Entries) > 0, nil
}

func (p *poller) append(w wireEntry) {
	env := p.c.env
	entry := live.Entry{
		Source: w.Source, Kind: w.Kind, Resource: w.Resource, Name: w.Name, Text: w.Text, File: w.File, Line: w.Line, Data: w.Data,
	}
	if w.At > 0 {
		entry.Time = time.UnixMilli(w.At)
	}
	if w.Client != "" {
		entry.Client = w.Client
		for _, client := range env.Config.Clients {
			if client.Identifier == w.Client {
				entry.Client = client.Name
			}
		}
	}
	if w.File != "" && env.Workspace != nil {
		if resolved := env.Workspace.Resolve(w.File); resolved != "" {
			entry.File = resolved
		}
	}
	if entry.Source != live.SourceClient {
		entry.Source = live.SourceServer
	}
	env.Timeline.Append(entry)
}
