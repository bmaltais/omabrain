package act

import (
	"cmp"
	"slices"
	"strings"
)

// What Redact removes from the shell lines of the person (docs/safety.md,
// "Secrets").
const (
	// MinSecret is the shortest value Secrets keeps: a shorter one would
	// replace common words and numbers in the output.
	MinSecret = 8
	redacted  = "[redacted]"
)

// secretNames are the parts of a variable's name that mark its value as a
// secret, in upper case.
var secretNames = []string{"KEY", "TOKEN", "SECRET", "PASSWORD"}

// Secrets is what Redact removes: the keys given (the values of the brains'
// keys) and the value of each variable of environ ("NAME=value", as
// os.Environ gives it) whose name holds KEY, TOKEN, SECRET or PASSWORD in any
// case. Values are trimmed of spaces, and those shorter than MinSecret are
// left out. The longest come first, so that one holding another goes whole.
func Secrets(environ, keys []string) []string {
	var out []string
	add := func(v string) {
		if v = strings.TrimSpace(v); len(v) >= MinSecret && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	for _, k := range keys {
		add(k)
	}
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		name = strings.ToUpper(name)
		if ok && slices.ContainsFunc(secretNames, func(s string) bool { return strings.Contains(name, s) }) {
			add(value)
		}
	}
	slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return out
}

// Redact replaces each of secrets in s with [redacted]. A secret that holds
// another must come first (Secrets orders them so).
func Redact(s string, secrets []string) string {
	pairs := make([]string, 0, 2*len(secrets))
	for _, v := range secrets {
		if v != "" {
			pairs = append(pairs, v, redacted)
		}
	}
	if len(pairs) == 0 {
		return s
	}
	return strings.NewReplacer(pairs...).Replace(s)
}
