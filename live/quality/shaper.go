package quality

import (
	"container/heap"
	"context"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

// maxBacklog is how long a datagram may wait behind the bandwidth limit before
// the simulated link drops it, as a real queue would.
const maxBacklog = 2 * time.Second

// Conditions describe one direction of the degraded link.
type Conditions struct {
	LatencyMs        int     `json:"latencyMs,omitempty"`
	JitterMs         int     `json:"jitterMs,omitempty"`
	LossPercent      float64 `json:"lossPercent,omitempty"`
	DuplicatePercent float64 `json:"duplicatePercent,omitempty"`
	ReorderPercent   float64 `json:"reorderPercent,omitempty"`
	BandwidthKbps    int     `json:"bandwidthKbps,omitempty"`
}

func (c Conditions) validate() error {
	percent := func(name string, v float64) error {
		if v < 0 || v > 100 {
			return live.Errorf(live.CodeInvalid, "%s must be between 0 and 100", name)
		}
		return nil
	}
	switch {
	case c.LatencyMs < 0 || c.LatencyMs > 10000:
		return live.Errorf(live.CodeInvalid, "latencyMs must be between 0 and 10000")
	case c.JitterMs < 0 || c.JitterMs > 10000:
		return live.Errorf(live.CodeInvalid, "jitterMs must be between 0 and 10000")
	case c.BandwidthKbps != 0 && (c.BandwidthKbps < 8 || c.BandwidthKbps > 1_000_000):
		return live.Errorf(live.CodeInvalid, "bandwidthKbps must be 0 (unlimited) or between 8 and 1000000")
	}
	for name, v := range map[string]float64{"lossPercent": c.LossPercent, "duplicatePercent": c.DuplicatePercent, "reorderPercent": c.ReorderPercent} {
		if err := percent(name, v); err != nil {
			return err
		}
	}
	return nil
}

// Random is the only source of chance, so that tests are deterministic.
type Random interface{ Float64() float64 }

type dropReason int

const (
	kept dropReason = iota
	droppedLoss
	droppedBacklog
)

// plan is the fate of one packet: when each copy is delivered.
type plan struct {
	dues      []time.Time
	reason    dropReason
	reordered bool
}

// shaper decides, per packet, when it is delivered. It is pure apart from its
// random source and the last times it handed out.
type shaper struct {
	mu       sync.Mutex
	c        Conditions
	rnd      Random
	nextFree time.Time
	lastDue  time.Time
}

func (s *shaper) set(c Conditions) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.c = c
}

func (s *shaper) conditions() Conditions {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func (s *shaper) chance(percent float64) bool {
	return percent > 0 && s.rnd.Float64()*100 < percent
}

// backlog is how far ahead the bandwidth limit is currently booked.
func (s *shaper) backlog(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return max(s.nextFree.Sub(now), 0)
}

// plan covers datagrams, which can be lost, duplicated and reordered, and
// streams (datagram false), where only delay and bandwidth apply: TCP would
// hide loss behind retransmissions anyway.
func (s *shaper) plan(now time.Time, size int, datagram bool) plan {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.c
	if datagram && s.chance(c.LossPercent) {
		return plan{reason: droppedLoss}
	}
	base := now
	if c.BandwidthKbps > 0 {
		start := now
		if s.nextFree.After(start) {
			start = s.nextFree
		}
		if datagram && start.Sub(now) > maxBacklog {
			return plan{reason: droppedBacklog}
		}
		s.nextFree = start.Add(time.Duration(size) * 8 * time.Millisecond / time.Duration(c.BandwidthKbps))
		base = s.nextFree
	}
	due := base.Add(ms(c.LatencyMs) + time.Duration(s.rnd.Float64()*float64(ms(c.JitterMs))))
	p := plan{}
	if datagram && s.chance(c.ReorderPercent) {
		// Held back past its successors, whatever the jitter.
		due = due.Add(ms(2*c.JitterMs + 20))
		p.reordered = true
	} else {
		// Jitter alone never reorders: a real link keeps its queue in order.
		if due.Before(s.lastDue) {
			due = s.lastDue
		}
		s.lastDue = due
	}
	p.dues = []time.Time{due}
	if datagram && s.chance(c.DuplicatePercent) {
		p.dues = append(p.dues, due.Add(time.Duration(s.rnd.Float64()*float64(ms(max(c.JitterMs, 5))))))
	}
	return p
}

type queued struct {
	due  time.Time
	seq  uint64
	size int
	fn   func()
}

type queueHeap []queued

func (h queueHeap) Len() int { return len(h) }
func (h queueHeap) Less(i, j int) bool {
	return h[i].due.Before(h[j].due) || (h[i].due.Equal(h[j].due) && h[i].seq < h[j].seq)
}
func (h queueHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *queueHeap) Push(x any)   { *h = append(*h, x.(queued)) }
func (h *queueHeap) Pop() any {
	old := *h
	item := old[len(old)-1]
	*h = old[:len(old)-1]
	return item
}

// delayQueue runs callbacks at their due time, in due order, with a bound on
// what it holds.
type delayQueue struct {
	mu       sync.Mutex
	items    queueHeap
	seq      uint64
	bytes    int
	wake     chan struct{}
	maxItems int
	maxBytes int
	now      func() time.Time
}

func newDelayQueue(maxItems, maxBytes int, now func() time.Time) *delayQueue {
	return &delayQueue{wake: make(chan struct{}, 1), maxItems: maxItems, maxBytes: maxBytes, now: now}
}

// push reports false when the queue is full.
func (q *delayQueue) push(due time.Time, size int, fn func()) bool {
	q.mu.Lock()
	if len(q.items) >= q.maxItems || q.bytes+size > q.maxBytes {
		q.mu.Unlock()
		return false
	}
	q.seq++
	heap.Push(&q.items, queued{due: due, seq: q.seq, size: size, fn: fn})
	q.bytes += size
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return true
}

func (q *delayQueue) run(ctx context.Context) {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		q.mu.Lock()
		var wait time.Duration = time.Hour
		if len(q.items) > 0 {
			wait = q.items[0].due.Sub(q.now())
			if wait <= 0 {
				item := heap.Pop(&q.items).(queued)
				q.bytes -= item.size
				q.mu.Unlock()
				item.fn()
				continue
			}
		}
		q.mu.Unlock()
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		case <-timer.C:
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}
}
