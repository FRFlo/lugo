package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

var (
	watchInterval = 5 * time.Second
	pollInterval  = 500 * time.Millisecond
	probeClient   = &http.Client{
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
)

// fetch reads a JSON document of the game endpoint.
func (s *service) fetch(ctx context.Context, path string) (map[string]any, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.probeURL+path, nil)
	if err != nil {
		return nil, false
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	var doc map[string]any
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&doc) != nil {
		return nil, false
	}
	return doc, true
}

// probe reports whether the game endpoint answers, as the FiveM client does.
func (s *service) probe(ctx context.Context) bool {
	if s.probeURL == "http://" {
		return false
	}
	if _, ok := s.fetch(ctx, "/info.json"); ok {
		return true
	}
	_, ok := s.fetch(ctx, "/dynamic.json")
	return ok
}

// watcher state shared with server.status.
type health struct {
	mu    sync.Mutex
	up    bool
	known bool
	since time.Time
}

// watch records up and down transitions. It polls one small document, writes
// nothing while the state is stable and needs two failures to declare a crash,
// so a slow answer is not reported as one.
func (s *service) watch(ctx context.Context) {
	failures := 0
	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()
	for {
		up := s.probe(ctx)
		if ctx.Err() != nil {
			return
		}
		if up {
			failures = 0
		} else {
			failures++
		}
		s.health.mu.Lock()
		previous, known := s.health.up, s.health.known
		change := (up && (!known || !previous)) || (!up && failures >= 2 && (!known || previous))
		if change {
			s.health.up, s.health.known, s.health.since = up, true, time.Now()
		}
		s.health.mu.Unlock()
		if change {
			s.recordTransition(ctx, up)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func (s *service) recordTransition(ctx context.Context, up bool) {
	entry := live.Entry{Kind: live.KindState, Name: "server", Text: "down"}
	if up {
		entry.Text = "up"
	} else if s.p != nil {
		callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if i, err := s.p.info(callCtx); err == nil {
			entry.Data = marshal(map[string]any{"process": withInfo(i)})
		}
		cancel()
	}
	s.append(entry)
}
