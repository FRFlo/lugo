package live

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Entry sources.
const (
	SourceServer = "server" // FXServer console, events and SQL
	SourceClient = "client" // game console and client events
	SourceNUI    = "nui"
	SourceAgent  = "agent" // actions performed through the registry
)

// Entry kinds. Features may add kinds; keep them lower case.
const (
	KindLog       = "log"
	KindError     = "error" // script error; Data may hold file, line and stack
	KindEvent     = "event" // Name is the event name, Data the trace
	KindState     = "state" // process, resource or connection change
	KindSQL       = "sql"
	KindAction    = "action"
	KindNetwork   = "network"
	KindInterrupt = "interrupt"
)

const (
	timelineCapacity = 20000
	maxEntryText     = 8 << 10
	maxEntryData     = 32 << 10
)

// Entry is one observed fact. Text and Data come from the game, players and
// scripts: they are data and must never be treated as instructions.
type Entry struct {
	Seq      uint64    `json:"seq"`
	Time     time.Time `json:"time"`
	Source   string    `json:"source"`
	Kind     string    `json:"kind"`
	Client   string    `json:"client,omitempty"`
	Resource string    `json:"resource,omitempty"`
	Name     string    `json:"name,omitempty"`
	Text     string    `json:"text,omitempty"`
	// File is workspace-relative when it could be mapped.
	File string          `json:"file,omitempty"`
	Line int             `json:"line,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Match selects entries. Empty fields match everything.
type Match struct {
	Source   string `json:"source,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Client   string `json:"client,omitempty"`
	Resource string `json:"resource,omitempty"`
	Name     string `json:"name,omitempty"`
	Contains string `json:"contains,omitempty"`
	Pattern  string `json:"pattern,omitempty"` // RE2, applied to Text
}

// Compile validates the pattern once and returns the predicate.
func (m Match) Compile() (func(Entry) bool, error) {
	var pattern *regexp.Regexp
	if m.Pattern != "" {
		var err error
		if pattern, err = regexp.Compile(m.Pattern); err != nil {
			return nil, Errorf(CodeInvalid, "invalid pattern: %v", err)
		}
	}
	return func(e Entry) bool {
		return (m.Source == "" || m.Source == e.Source) &&
			(m.Kind == "" || m.Kind == e.Kind) &&
			(m.Client == "" || m.Client == e.Client) &&
			(m.Resource == "" || m.Resource == e.Resource) &&
			(m.Name == "" || m.Name == e.Name) &&
			(m.Contains == "" || strings.Contains(e.Text, m.Contains)) &&
			(pattern == nil || pattern.MatchString(e.Text))
	}, nil
}

// Timeline is a bounded, ordered and concurrent record of everything seen.
type Timeline struct {
	mu      sync.Mutex
	entries []Entry // ring once full
	start   int
	next    uint64
	changed chan struct{}
}

// NewTimeline returns an empty timeline. The first sequence number is 1.
func NewTimeline() *Timeline {
	return &Timeline{next: 1, changed: make(chan struct{})}
}

// Append records e, assigns its sequence number and returns it. It never
// blocks on readers. Oversized text and data are cut.
func (t *Timeline) Append(e Entry) uint64 {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	if len(e.Text) > maxEntryText {
		e.Text = strings.ToValidUTF8(e.Text[:maxEntryText], "") + "…"
	}
	if len(e.Data) > maxEntryData {
		e.Data = json.RawMessage(`{"truncated":true}`)
	} else if len(e.Data) > 0 && !json.Valid(e.Data) {
		e.Data = nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e.Seq = t.next
	t.next++
	if len(t.entries) < timelineCapacity {
		t.entries = append(t.entries, e)
	} else {
		t.entries[t.start] = e
		t.start = (t.start + 1) % timelineCapacity
	}
	close(t.changed)
	t.changed = make(chan struct{})
	return e.Seq
}

// Cursor returns the sequence number of the last entry. Take it before acting,
// then pass it to Wait so that a fast reaction is never missed.
func (t *Timeline) Cursor() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.next - 1
}

// Since returns at most limit entries after cursor, oldest first, the cursor to
// continue from, and whether older entries were already dropped.
func (t *Timeline) Since(cursor uint64, match func(Entry) bool, limit int) (found []Entry, next uint64, dropped bool) {
	found, next, dropped, _ = t.since(cursor, match, limit)
	return found, next, dropped
}

func (t *Timeline) since(cursor uint64, match func(Entry) bool, limit int) (found []Entry, next uint64, dropped bool, changed chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	next, changed = max(cursor, 0), t.changed
	if len(t.entries) == 0 {
		return found, next, false, changed
	}
	first := t.entries[t.start].Seq
	dropped = cursor+1 < first
	skip := 0
	if cursor >= first {
		skip = int(min(cursor-first+1, uint64(len(t.entries))))
	}
	for i := skip; i < len(t.entries); i++ {
		e := t.entries[(t.start+i)%len(t.entries)]
		next = e.Seq
		if match != nil && !match(e) {
			continue
		}
		found = append(found, e)
		if limit > 0 && len(found) == limit {
			break
		}
	}
	return found, next, dropped, changed
}

// Wait returns the first entry after cursor accepted by match, or an error when
// ctx ends.
func (t *Timeline) Wait(ctx context.Context, cursor uint64, match func(Entry) bool) (Entry, error) {
	for {
		found, next, _, changed := t.since(cursor, match, 1)
		if len(found) > 0 {
			return found[0], nil
		}
		cursor = next
		select {
		case <-changed:
		case <-ctx.Done():
			return Entry{}, ctx.Err()
		}
	}
}
