package term

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEffortIsSetForOneRequestOnly(t *testing.T) {
	files := promptFiles()
	b := &fakeBrain{replies: []string{`{"say":"a"}`, `{"say":"b"}`, `{"say":"c"}`, `{"say":"d"}`}}
	r := newRigPrompt(t, b, files)
	r.run(r.enter("/effort high explain it"))
	r.run(r.enter("explain it again"))
	r.run(r.enter("/effort max /claude explain the pin"))
	r.run(r.enter("/effort medium /shown fix the bug"))
	if len(b.seen) != 4 {
		t.Fatalf("%d calls:\n%s", len(b.seen), r.text())
	}
	// The rig's --effort is low, which the next request has again.
	for i, want := range []string{"high", "low", "max", "medium"} {
		if b.seen[i].Effort != want {
			t.Errorf("call %d: effort %q, want %q", i, b.seen[i].Effort, want)
		}
	}
	for i, want := range []string{"# Request\nexplain it", "# Request\nexplain it again", "# Request\nexplain the pin", "# Request\nfix the bug"} {
		if got := b.seen[i].Messages[0].Text; !strings.HasSuffix(strings.TrimSpace(got), want) {
			t.Errorf("call %d lacks %q:\n%s", i, want, got)
		}
	}
	if !strings.Contains(b.seen[3].Messages[0].Text, "Steps of shown.") {
		t.Error("/effort before a skill lost the skill")
	}
}

func TestEffortAloneShowsTheCurrentOne(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	if err := os.WriteFile(filepath.Join(r.config, "roles.toml"), []byte("[build]\neffort = \"high\"\n[chat]\nbrain = \"claude\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.set.Refresh()
	r.run(r.enter("/effort"))
	if !strings.Contains(r.text(), "effort: low for every request (--effort)") || strings.Contains(r.text(), "role build") {
		t.Errorf("with --effort:\n%s", r.text())
	}
	r.printed, r.m.cfg.Effort = nil, ""
	r.run(r.enter("/effort"))
	for _, want := range []string{"no --effort given", "role build: effort high", "/effort LEVEL request"} {
		if !strings.Contains(r.text(), want) {
			t.Errorf("without --effort, lacks %q:\n%s", want, r.text())
		}
	}
	if strings.Contains(r.text(), "role chat") {
		t.Errorf("a role with no effort is listed:\n%s", r.text())
	}
}

func TestAnEffortLineThatCannotRunAsksNoBrain(t *testing.T) {
	for line, want := range map[string]string{
		"/effort huge explain it":   `unknown effort "huge"`,
		"/effort low":               "usage: /effort low request",
		"/effort low /brains":       "goes before a request",
		"/effort low /effort max x": "goes before a request",
		"/effort low /claude":       "usage: /claude request",
	} {
		b := &fakeBrain{}
		r := newRig(t, b)
		r.run(r.enter(line))
		if len(b.seen) != 0 || r.m.running || !strings.Contains(r.text(), want) {
			t.Errorf("%q: asked %d times, printed:\n%s\nwant %q", line, len(b.seen), r.text(), want)
		}
	}
}

func TestEffortWhileATurnRuns(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.enter("please think") // running, not yet finished
	r.printed = nil
	r.run(r.enter("/effort"))
	if !strings.Contains(r.text(), "effort: low") {
		t.Errorf("/effort alone during a turn: %q", r.printed)
	}
	r.printed = nil
	r.enter("/effort high explain it")
	if !strings.Contains(r.text(), "busy:") || r.m.ta.Value() != "/effort high explain it" {
		t.Errorf("a request during a turn: %q, prompt %q", r.printed, r.m.ta.Value())
	}
}

func TestEffortBeforeAForcedLine(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"a"}`}}
	r := newRigPrompt(t, b, promptFiles())
	r.run(r.enter("/effort high ? explain it"))
	r.run(r.enter("/effort high ! ls"))
	if len(b.seen) != 1 {
		t.Fatalf("%d calls:\n%s", len(b.seen), r.text())
	}
	if got := strings.TrimSpace(b.seen[0].Messages[0].Text); !strings.HasSuffix(got, "# Request\nexplain it") || b.seen[0].Effort != "high" {
		t.Errorf("effort %q, request:\n%s", b.seen[0].Effort, got)
	}
	if !strings.Contains(r.text(), "not before a shell line") {
		t.Errorf("/effort before ! was not refused:\n%s", r.text())
	}
}
