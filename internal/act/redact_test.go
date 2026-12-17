package act

import (
	"slices"
	"strings"
	"testing"
)

func TestSecretsPicksKeysAndSecretVariables(t *testing.T) {
	environ := []string{
		"PATH=/usr/bin:/bin",
		"my_api_key=lower-case-name-1",
		"GitHub_Token= ghp_mixedcase ",
		"DB_PASSWORD=hunter22hunter",
		"AWS_SECRET_ACCESS_KEY=aws-secret-value-long",
		"SHORT_KEY=1234567",        // under MinSecret
		"DUP_TOKEN=brain-key-0001", // also a brain's key
		"NOEQUALSKEY",
		"HOME=/home/someone/long",
	}
	got := Secrets(environ, []string{"brain-key-0001", "short", "  sk-from-a-key-file\n"})
	want := []string{"aws-secret-value-long", "sk-from-a-key-file", "lower-case-name-1", "brain-key-0001", "hunter22hunter", "ghp_mixedcase"}
	if !slices.Equal(got, want) {
		t.Errorf("Secrets = %q\nwant      %q", got, want)
	}
}

func TestRedact(t *testing.T) {
	cases := []struct {
		name    string
		s       string
		secrets []string
		want    string
	}{
		{"none", "a b", nil, "a b"},
		{"empty secret is ignored", "a b", []string{""}, "a b"},
		{"every match", "K=abcdefgh; echo abcdefgh", []string{"abcdefgh"}, "K=[redacted]; echo [redacted]"},
		{"longer goes whole", "x abcdefgh12345 y", Secrets(nil, []string{"abcdefgh", "abcdefgh12345"}), "x [redacted] y"},
		{"two secrets", "one-secret two-secret", []string{"one-secret", "two-secret"}, "[redacted] [redacted]"},
	}
	for _, c := range cases {
		if got := Redact(c.s, c.secrets); got != c.want {
			t.Errorf("%s: Redact = %q, want %q", c.name, got, c.want)
		}
	}
}

// The caller keeps only the end of a long output, so it can start with the
// rest of a secret, which no longer matches.
func TestTheRestOfASecretAtACutIsDropped(t *testing.T) {
	const key = "sk-0123456789abcdef"
	raw := []byte(key[5:] + " and the rest of that line\nok\n")
	out := NewShellLine("x", 0, raw, true, []string{key}).Output
	if strings.Contains(out, key[5:]) || !strings.HasSuffix(out, "\nok") {
		t.Errorf("output = %q", out)
	}
}

// A key learned after its line was recorded (discovery, /brains refresh) no
// longer matches when a cut split it: the rest of it goes when a turn takes
// the line. Each line here keeps one half of the key.
func TestALateSecretSplitByACutIsDropped(t *testing.T) {
	const key = "sk-0123456789abcdef"
	fill := func(n int) string { return strings.Repeat("y", n) }
	for name, l := range map[string]ShellLine{
		"the terminal bytes": NewShellLine("x", 0, []byte(key[5:]+" rest\nok\n"), true, nil),
		// One long line, so no newline follows the cut.
		"the end of the output": NewShellLine("x", 0, []byte(key+fill(MaxShellOutput-30)), false, nil),
		"the command":           NewShellLine(strings.Repeat("c", maxShellCommand-8)+key, 0, nil, false, nil),
	} {
		var log ShellLog
		log.Add(l)
		before := log.section()
		if !strings.Contains(before, "0123") && !strings.Contains(before, "abcdef") {
			t.Fatalf("%s: the test cuts nothing in half:\n%s", name, before)
		}
		late := log.Redact([]string{key})
		if got := late.section(); strings.Contains(got, "0123") || strings.Contains(got, "abcdef") {
			t.Errorf("%s: a piece of the key is left:\n%.300s", name, got)
		}
		// The same secrets again take nothing more, and the log is untouched.
		if again := late.Redact([]string{key}).section(); again != late.section() || log.section() != before {
			t.Errorf("%s: a second pass changed the lines", name)
		}
	}
}

// What was dropped when the line was recorded is not dropped again.
func TestASecretKnownAtOnceIsDroppedOnce(t *testing.T) {
	secrets := []string{"sk-0123456789abcdef"}
	var log ShellLog
	log.Add(NewShellLine(strings.Repeat("c", 2*maxShellCommand), 0, []byte(strings.Repeat("word ", 2000)), true, secrets))
	if got := log.Redact(secrets).section(); got != log.section() {
		t.Errorf("the turn cut more:\n%.100s\n%.100s", got, log.section())
	}
}

func TestAShellLineIsRedactedBeforeItIsCut(t *testing.T) {
	const key = "sk-0123456789abcdef"
	secrets := []string{key}
	l := NewShellLine("export K="+key+"; env", 0, []byte("K="+key+"\nok\n"), false, secrets)
	if strings.Contains(l.Command+l.Output, key) || l.Command != "export K=[redacted]; env" || l.Output != "K=[redacted]\nok" {
		t.Errorf("line = %+v", l)
	}
	// The output is cut after the redaction, so it still fits its cap.
	big := []byte(strings.Repeat(key+"\n", MaxShellOutput))
	if out := NewShellLine("x", 0, big, false, secrets).Output; len(out) > MaxShellOutput || strings.Contains(out, key) {
		t.Errorf("output of %d bytes, key kept: %v", len(out), strings.Contains(out, key))
	}
}
