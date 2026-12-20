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

// isQuota reports whether a CLI's own text says its account's quota, usage
// limit or rate limit is spent.
func isQuota(text string) bool {
	lower := strings.ToLower(text)
	for _, w := range []string{"quota", "rate limit", "rate-limit", "rate limited", "usage limit", "hit your limit", "limit reached", "too many requests"} {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

// cliFailure is the error of a CLI that reported a failure in its own words:
// a spent quota wraps ErrQuota, so the brain goes down, else it is a bad answer.
func cliFailure(prefix, text string) error {
	if isQuota(text) {
		return fmt.Errorf("%w: %s", ErrQuota, text)
	}
	return fmt.Errorf("%s: %s", prefix, text)
}

// quotaNotice moves an answer that is only a CLI's "Error: ... quota" message
// into r.Notice, so nativeReply reports it and no model words are taken for it.
func quotaNotice(r *Reply) {
	if text := strings.TrimSpace(r.Text); strings.HasPrefix(text, "Error:") && isQuota(text) {
		r.Notice, r.Text = text, ""
	}
}

// noAnswerError is the error of an empty answer. When the CLI printed an error
// notice, that text is the reason, and a quota notice wraps ErrQuota.
func noAnswerError(notice string) error {
	notice = strings.TrimSpace(notice)
	if notice == "" {
		return errors.New("the CLI gave no answer")
	}
	return cliFailure("the CLI gave no answer", strings.TrimSpace(strings.TrimPrefix(notice, "Error:")))
}
