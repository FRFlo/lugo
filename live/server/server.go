// Package server controls the FXServer process of the development server
// through a panel (Pterodactyl, Pelican, txAdmin) or a local process, and
// records its console in the timeline.
package server

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/server/console"
)

// flushQuiet is how long the console must be silent before held-back lines are
// recorded.
var flushQuiet = 250 * time.Millisecond

// Register adds the server.* actions and starts the console and state
// watchers. It never fails because the server or its panel is offline.
func Register(env *live.Env) error {
	s := &service{env: env, p: newProvider(env), probeURL: "http://" + env.Config.Server.Address}
	s.parser = console.NewParser(env.Workspace.Resolve)
	env.Registry.Add(s.actions()...)
	if s.p != nil {
		env.Closing.Go(func() { s.p.stream(env.Context, sink{line: s.feed, state: s.recordState}) })
		go s.flushLoop(env.Context)
	}
	if env.Config.Server.Address != "" {
		go s.watch(env.Context)
	}
	return nil
}

type service struct {
	env      *live.Env
	p        provider // nil when no provider is configured
	probeURL string
	health   health

	mu       sync.Mutex // guards the console state below
	parser   *console.Parser
	partial  string
	lastFeed time.Time
}

func (s *service) append(e live.Entry) {
	e.Source = live.SourceServer
	s.env.Timeline.Append(e)
}

func (s *service) recordState(text string) {
	s.append(live.Entry{Kind: live.KindState, Name: "process", Text: text})
}

// feed receives raw console text. Chunks may end in the middle of a line.
func (s *service) feed(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastFeed = time.Now()
	text = s.partial + text
	lines := strings.Split(text, "\n")
	s.partial = lines[len(lines)-1]
	for _, line := range lines[:len(lines)-1] {
		s.parse(line)
	}
}

func (s *service) parse(line string) {
	if entry, ok := s.parser.Line("", line); ok {
		s.append(entry)
	}
}

// flushLoop emits what the parser holds back once the console goes quiet: a
// line without newline and the stack of a script error.
func (s *service) flushLoop(ctx context.Context) {
	ticker := time.NewTicker(flushQuiet / 2)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.mu.Lock()
			if time.Since(s.lastFeed) > flushQuiet {
				if s.partial != "" {
					s.parse(s.partial)
					s.partial = ""
				}
				for {
					entry, ok := s.parser.Flush()
					if !ok {
						break
					}
					s.append(entry)
				}
			}
			s.mu.Unlock()
		case <-ctx.Done():
			return
		}
	}
}

// lastErrors returns the most recent script errors and the log lines before.
func (s *service) recent(kind string, limit int) []live.Entry {
	match, _ := live.Match{Source: live.SourceServer, Kind: kind}.Compile()
	found, _, _ := s.env.Timeline.Since(0, match, 0)
	if len(found) > limit {
		found = found[len(found)-limit:]
	}
	return found
}

func marshal(v any) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}
