package brain

import (
	"errors"
	"fmt"
	"strings"
)

// DownError means the transport failed: the program is missing, it crashed
// or it timed out. The brain gave no answer to judge. The router will treat
// it as result "down" (docs/data-model.md).
type DownError struct {
	Brain  string
	Reason string
}

func (e *DownError) Error() string { return fmt.Sprintf("brain %s is down: %s", e.Brain, e.Reason) }

// AnswerError means the transport worked but the answer is bad: the CLI
// reported an error, sent no result, or showed a tool event.
type AnswerError struct {
	Brain  string
	Reason string
	// Cause is ErrToolUse when the tools-off lock failed, else nil.
	Cause error
}

func (e *AnswerError) Error() string {
	return fmt.Sprintf("brain %s gave a bad answer: %s", e.Brain, e.Reason)
}
func (e *AnswerError) Unwrap() error { return e.Cause }

// ErrToolUse marks an answer whose stream showed a tool event. The tools of
// an agent CLI must stay off (docs/brains.md), so this is never retried.
var ErrToolUse = errors.New("tool event in the stream")

// IsDown reports whether err is a transport failure.
func IsDown(err error) bool {
	var d *DownError
	return errors.As(err, &d)
}

// ErrQuota marks a CLI that says its account's quota or rate limit is spent.
// The brain is down until it resets: a retry at higher effort cannot work.
var ErrQuota = errors.New("quota or rate limit spent")

// noAnswerError is the error of an empty answer. When the CLI printed an error
// notice, that text is the reason, and a quota notice wraps ErrQuota.
func noAnswerError(notice string) error {
	notice = strings.TrimSpace(notice)
	if notice == "" {
		return errors.New("the CLI gave no answer")
	}
	notice = strings.TrimSpace(strings.TrimPrefix(notice, "Error:"))
	lower := strings.ToLower(notice)
	if strings.Contains(lower, "quota") || strings.Contains(lower, "rate limit") || strings.Contains(lower, "too many requests") {
		return fmt.Errorf("%w: %s", ErrQuota, notice)
	}
	return fmt.Errorf("the CLI gave no answer: %s", notice)
}
