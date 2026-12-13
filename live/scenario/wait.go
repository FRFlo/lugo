package scenario

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/FRFlo/lugo/live"
)

// awaitEntry waits for the first entry after cursor that matches.
func awaitEntry(ctx context.Context, tl *live.Timeline, cursor uint64, m EntryMatch, within time.Duration) (live.Entry, error) {
	match, err := m.compile()
	if err != nil {
		return live.Entry{}, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	entry, err := tl.Wait(waitCtx, cursor, match)
	switch {
	case err == nil:
		return entry, nil
	case ctx.Err() != nil:
		return live.Entry{}, ctx.Err()
	}
	return live.Entry{}, live.Errorf(live.CodeTimeout, "no entry matching %s appeared within %s", m, within)
}

// awaitNone returns nil when no entry matches during the whole period. An
// entry already recorded after cursor counts.
func awaitNone(ctx context.Context, tl *live.Timeline, cursor uint64, m EntryMatch, period time.Duration) error {
	entry, err := awaitEntry(ctx, tl, cursor, m, period)
	switch {
	case err == nil:
		return live.Errorf(live.CodeFailed, "unexpected entry #%d matching %s: %s", entry.Seq, m, truncate(entry.Text, 200))
	case live.AsError(err).Code == live.CodeTimeout && ctx.Err() == nil:
		return nil
	}
	return err
}

func seconds(value, fallback int) time.Duration {
	if value <= 0 {
		value = fallback
	}
	return time.Duration(min(value, maxWaitSec)) * time.Second
}

type waitEntryArgs struct {
	EntryMatch
	Cursor     *uint64 `json:"cursor,omitempty"`
	TimeoutSec int     `json:"timeoutSec,omitempty"`
	Absent     bool    `json:"absent,omitempty"`
}

func (f *feature) waitEntry(ctx context.Context, raw json.RawMessage) (any, error) {
	var args waitEntryArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	if args.TimeoutSec < 0 || args.TimeoutSec > maxWaitSec {
		return nil, live.Errorf(live.CodeInvalid, "timeoutSec must be between 1 and %d", maxWaitSec)
	}
	tl := f.env.Timeline
	cursor := tl.Cursor()
	if args.Cursor != nil {
		cursor = *args.Cursor
	}
	if args.Absent {
		if err := awaitNone(ctx, tl, cursor, args.EntryMatch, seconds(args.TimeoutSec, defaultForSec)); err != nil {
			return nil, err
		}
		return map[string]any{"absent": true, "cursor": tl.Cursor()}, nil
	}
	entry, err := awaitEntry(ctx, tl, cursor, args.EntryMatch, seconds(args.TimeoutSec, 30))
	if err != nil {
		return nil, err
	}
	return map[string]any{"entry": entry, "cursor": entry.Seq}, nil
}

type waitUntilArgs struct {
	Action     string          `json:"action"`
	With       json.RawMessage `json:"with,omitempty"`
	Conditions []Condition     `json:"conditions"`
	TimeoutSec int             `json:"timeoutSec,omitempty"`
	IntervalMs int             `json:"intervalMs,omitempty"`
}

func (f *feature) waitUntil(ctx context.Context, raw json.RawMessage) (any, error) {
	var args waitUntilArgs
	if err := live.Decode(raw, &args); err != nil {
		return nil, err
	}
	if len(args.Conditions) == 0 {
		return nil, live.Errorf(live.CodeInvalid, "conditions must not be empty")
	}
	if args.TimeoutSec < 0 || args.TimeoutSec > maxWaitSec || args.IntervalMs < 0 {
		return nil, live.Errorf(live.CodeInvalid, "timeoutSec must be between 1 and %d", maxWaitSec)
	}
	action, ok := f.actions()[args.Action]
	if !ok {
		return nil, live.Errorf(live.CodeNotFound, "unknown action %q", args.Action)
	}
	if !action.ReadOnly || strings.HasPrefix(args.Action, "wait.") {
		return nil, live.Errorf(live.CodeNotAllowed, "wait.until only polls read-only actions, and %s is not one", args.Action).
			WithHint("Use a read-only action such as live.status or player.state, or a scenario step.")
	}
	interval := 500 * time.Millisecond
	if args.IntervalMs > 0 {
		interval = max(time.Duration(args.IntervalMs)*time.Millisecond, 20*time.Millisecond)
	}
	deadline := time.Now().Add(seconds(args.TimeoutSec, 30))
	var last any
	var lastErr *live.Error
	var failing string
	for {
		result, err := f.env.Registry.Call(ctx, args.Action, args.With)
		switch {
		case err == nil:
			lastErr = nil
			if last, err = normalize(result); err != nil {
				return nil, err
			}
			failing = ""
			for _, c := range args.Conditions {
				ok, actual, err := c.Check(last)
				if err != nil {
					return nil, err
				}
				if !ok {
					failing = fmt.Sprintf("%s (actual: %s)", c, actual)
					break
				}
			}
			if failing == "" {
				return map[string]any{"met": true, "value": last}, nil
			}
		case ctx.Err() != nil:
			return nil, err
		default:
			lastErr = live.AsError(err)
			switch lastErr.Code {
			case live.CodeInvalid, live.CodeNotFound, live.CodeNotAllowed, live.CodeNotConfigured, live.CodeStopped:
				return nil, err
			}
		}
		if !time.Now().Add(interval).Before(deadline) {
			break
		}
		select {
		case <-time.After(interval):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	message := "conditions not met before the deadline"
	if lastErr != nil {
		message = fmt.Sprintf("%s: the last call of %s failed: %s", message, args.Action, lastErr)
	} else {
		message = fmt.Sprintf("%s: %s; last value: %s", message, failing, truncate(text(last), 1500))
	}
	return nil, live.Errorf(live.CodeTimeout, "%s", message)
}
