package server

import "time"

// backoff doubles from one second to a cap.
type backoff struct {
	current, limit time.Duration
}

var backoffLimit = 30 * time.Second
var backoffStart = time.Second

func newBackoff() *backoff { return &backoff{current: backoffStart, limit: backoffLimit} }

func (b *backoff) reset() { b.current = backoffStart }

// floor makes the next waits at least d.
func (b *backoff) floor(d time.Duration) { b.current = max(b.current, d) }

func (b *backoff) next() time.Duration {
	d := b.current
	b.current = min(b.current*2, max(b.limit, d))
	return d
}
