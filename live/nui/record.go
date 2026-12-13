package nui

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Record types kept in the rings.
const (
	typeConsole   = "console"
	typeException = "exception"
	typeMessage   = "message"
	typeCallback  = "callback"
	typeRequest   = "request"
)

// record is one observation of a page. The timeline gets a summary; the rings
// keep the detail an agent asks for.
type record struct {
	Seq      uint64          `json:"seq"`
	Time     time.Time       `json:"time"`
	Type     string          `json:"type"`
	Resource string          `json:"resource,omitempty"`
	Level    string          `json:"level,omitempty"`
	Text     string          `json:"text,omitempty"`
	URL      string          `json:"url,omitempty"`
	File     string          `json:"file,omitempty"`
	Line     int             `json:"line,omitempty"`
	Method   string          `json:"method,omitempty"`
	Status   int             `json:"status,omitempty"`
	Duration int64           `json:"durationMs,omitempty"`
	Error    string          `json:"error,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"`
}

// ring keeps the newest records and wakes waiters when one is added.
type ring struct {
	mu      sync.Mutex
	items   []record
	start   int
	next    uint64
	size    int
	changed chan struct{}
}

func newRing(size int) *ring { return &ring{next: 1, size: size, changed: make(chan struct{})} }

func (r *ring) add(rec record) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec.Seq = r.next
	r.next++
	if len(r.items) < r.size {
		r.items = append(r.items, rec)
	} else {
		r.items[r.start] = rec
		r.start = (r.start + 1) % r.size
	}
	close(r.changed)
	r.changed = make(chan struct{})
	return rec.Seq
}

// read returns the newest limit matching records when since is 0, else the
// first limit matching records after since. The cursor continues from there.
func (r *ring) read(since uint64, limit int, keep func(*record) bool) (out []record, cursor uint64) {
	out, cursor, _ = r.scan(since, limit, keep)
	return out, cursor
}

func (r *ring) scan(since uint64, limit int, keep func(*record) bool) (out []record, cursor uint64, changed chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cursor, changed = r.next-1, r.changed
	for i := 0; i < len(r.items); i++ {
		rec := &r.items[(r.start+i)%len(r.items)]
		if rec.Seq <= since || keep != nil && !keep(rec) {
			continue
		}
		out = append(out, *rec)
	}
	switch {
	case since == 0 && len(out) > limit:
		out = out[len(out)-limit:]
	case len(out) > limit:
		out = out[:limit]
		cursor = out[limit-1].Seq
	}
	return out, cursor, changed
}

// wait returns the first record after since accepted by keep.
func (r *ring) wait(ctx context.Context, since uint64, keep func(*record) bool) (record, bool) {
	for {
		out, cursor, changed := r.scan(since, 1, keep)
		if len(out) > 0 {
			return out[0], true
		}
		since = max(since, cursor)
		select {
		case <-changed:
		case <-ctx.Done():
			return record{}, false
		}
	}
}

// pageURL describes where a frame or a script comes from.
type pageURL struct {
	resource string // lower case, as the browser reports host names
	path     string
}

// parseURL understands nui://<resource>/<path> and
// https://cfx-nui-<resource>/<path>, the two forms FiveM serves resources on.
func parseURL(raw string) pageURL {
	u, err := url.Parse(raw)
	if err != nil {
		return pageURL{}
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case u.Scheme == "nui" && host != "":
	case u.Scheme == "https" && strings.HasPrefix(host, "cfx-nui-"):
		host = strings.TrimPrefix(host, "cfx-nui-")
	default:
		return pageURL{}
	}
	return pageURL{resource: host, path: strings.TrimPrefix(u.Path, "/")}
}

// publicURL drops the query and fragment, which may carry tokens.
func publicURL(raw string) string {
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		return raw[:i]
	}
	return raw
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

func (r *ring) cursor() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.next - 1
}
