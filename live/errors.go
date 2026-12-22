package live

import (
	"context"
	"errors"
	"fmt"
)

// Stable error codes let an agent choose a recovery without parsing text.
const (
	CodeNotConfigured = "not_configured" // the feature needs configuration
	CodeNotAllowed    = "not_allowed"    // refused by policy; do not retry
	CodeInvalid       = "invalid_argument"
	CodeUnavailable   = "unavailable" // server, game or panel is not reachable
	CodeTimeout       = "timeout"
	CodeNotFound      = "not_found"
	CodeStopped       = "stopped" // emergency stop or a task limit
	CodeFailed        = "failed"  // the target reported an error
	CodeUnsupported   = "unsupported"
)

// Error is an action failure with a stable code.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Hint says what the agent or the user can do next.
	Hint string `json:"hint,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Errorf builds an Error.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// WithHint returns a copy of e carrying a hint.
func (e *Error) WithHint(hint string) *Error {
	copied := *e
	copied.Hint = hint
	return &copied
}

// AsError converts any error, mapping context errors to stable codes.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var live *Error
	if errors.As(err, &live) {
		return live
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Errorf(CodeTimeout, "the action did not finish in time")
	}
	if errors.Is(err, context.Canceled) {
		return Errorf(CodeStopped, "the action was cancelled")
	}
	return Errorf(CodeFailed, "%v", err)
}
