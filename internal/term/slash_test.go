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
	r.run(r.enter("/effort medium /shown explain the bug"))
	if len(b.seen) != 4 {
		t.Fatalf("%d calls:\n%s", len(b.seen), r.text())
	}
	// The rig's --effort is low, which the next request has again.
	for i, want := range []string{"high", "low", "max", "medium"} {
		if b.seen[i].Effort != want {
			t.Errorf("call %d: effort %q, want %q", i, b.seen[i].Effort, want)
		}
	}
	for i, want := range []string{"# Request\nexplain it", "# Request\nexplain it again", "# Request\nexplain the pin", "# Request\nexplain the bug"} {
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
	if !strings.Contains(r.text(), "effort: low for every request (--effort or /effort LEVEL)") || strings.Contains(r.text(), "role build") {
		t.Errorf("with --effort:\n%s", r.text())
	}
	r.printed, r.m.cfg.Effort = nil, ""
	r.run(r.enter("/effort"))
	for _, want := range []string{"none set (--effort", "role build: effort high", "/effort LEVEL request"} {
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
		"/effort huge":              `unknown effort "huge"`,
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

// /effort LEVEL alone sets the effort of the session: the status line shows it
// at once, every later request asks for it, and /effort default undoes it.
func TestEffortAloneWithALevelSetsTheSession(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"a"}`, `{"say":"b"}`, `{"say":"c"}`}}
	r := newRig(t, b)
	r.run(r.enter("/effort high"))
	if got := r.m.statusNow().Effort; got != "high" {
		t.Errorf("status line after /effort high: %q", got)
	}
	if !strings.Contains(r.text(), "effort: high for every request") {
		t.Errorf("no confirmation:\n%s", r.text())
	}
	r.run(r.enter("explain it"))
	r.run(r.enter("explain it again"))
	r.run(r.enter("/effort default"))
	if got := r.m.statusNow().Effort; got != "default" {
		t.Errorf("status line after /effort default: %q", got)
	}
	r.run(r.enter("and once more"))
	if len(b.seen) != 3 {
		t.Fatalf("%d calls:\n%s", len(b.seen), r.text())
	}
	for i, want := range []string{"high", "high", ""} {
		if b.seen[i].Effort != want {
			t.Errorf("call %d: effort %q, want %q", i, b.seen[i].Effort, want)
		}
	}
}

// While a request at /effort LEVEL runs, the status line shows its effort, and
// shows the session's again after it.
func TestTheStatusLineShowsTheEffortOfARequest(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.enter("/effort max please think") // running, not yet finished
	if got := r.m.statusNow().Effort; got != "max" {
		t.Errorf("status line during the request: %q", got)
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
	if len(r.m.queue) != 1 || r.m.queue[0].raw != "/effort high explain it" || r.m.ta.Value() != "" {
		t.Errorf("a request during a turn: queue=%v, prompt %q", r.m.queue, r.m.ta.Value())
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

// roles.toml for the effort tests: every task type pins high, with an entry of
// its own for alpha (minimal) and beta (low).
func effortRoles() string {
	var out string
	for _, r := range []string{"build", "edit", "chat"} {
		out += "[" + r + "]\neffort = \"high\"\n[" + r + ".effort_by_brain]\nalpha = \"minimal\"\nbeta = \"low\"\n"
	}
	return out
}

func newEffortRig(t *testing.T, alpha, beta *fakeBrain, noFallback bool) *rig {
	t.Helper()
	r := newRigCfg(t, map[string]*fakeBrain{"alpha": alpha, "beta": beta}, func(c *Config) {
		c.Effort, c.NoFallback = "", noFallback
	})
	if err := os.WriteFile(filepath.Join(r.config, "roles.toml"), []byte(effortRoles()), 0o600); err != nil {
		t.Fatal(err)
	}
	r.set.Refresh()
	return r
}

// A request's /effort beats effort_by_brain, which beats the role's effort,
// and --effort sits between the request's and the table.
func TestRequestEffortBeatsTheTableWhichBeatsTheRoleEffort(t *testing.T) {
	beta := &fakeBrain{replies: []string{`{"say":"a"}`, `{"say":"b"}`, `{"say":"c"}`, `{"say":"d"}`}}
	r := newEffortRig(t, &fakeBrain{}, beta, false)
	r.run(r.enter("/beta explain it"))
	r.run(r.enter("/effort xhigh /beta explain it"))
	r.m.cfg.Effort = "max" // --effort
	r.run(r.enter("/beta explain it"))
	r.run(r.enter("/effort xhigh /beta explain it"))
	var got []string
	for _, s := range beta.seen {
		got = append(got, s.Effort)
	}
	if want := "low,xhigh,max,xhigh"; strings.Join(got, ",") != want {
		t.Errorf("efforts = %v, want %s:\n%s", got, want, r.text())
	}
}

// A fallback after a pinned brain fails is asked at its own entry, unless the
// request or --effort gave a value, which holds for it too.
func TestAFallbackGetsItsOwnEffortUnlessOneWasGiven(t *testing.T) {
	alpha := &fakeBrain{replies: []string{`{"say":"a"}`, `{"say":"b"}`, `{"say":"c"}`}}
	r := newEffortRig(t, alpha, &fakeBrain{down: true}, false)
	r.run(r.enter("/beta explain it"))
	r.run(r.enter("/effort xhigh /beta explain it"))
	r.m.cfg.Effort = "max"
	r.run(r.enter("/beta explain it"))
	var got []string
	for _, s := range alpha.seen {
		got = append(got, s.Effort)
	}
	if want := "minimal,xhigh,max"; strings.Join(got, ",") != want {
		t.Errorf("fallback efforts = %v, want %s:\n%s", got, want, r.text())
	}
}

// --no-fallback holds for every request of the terminal, with /effort too.
func TestNoFallbackHoldsWithSlashEffort(t *testing.T) {
	alpha := &fakeBrain{replies: []string{`{"say":"a"}`}}
	r := newEffortRig(t, alpha, &fakeBrain{down: true}, true)
	r.run(r.enter("/effort xhigh /beta explain it"))
	r.run(r.enter("/beta explain it"))
	if len(alpha.seen) != 0 || strings.Count(r.text(), "fallback is off") != 2 {
		t.Errorf("alpha asked %d times:\n%s", len(alpha.seen), r.text())
	}
}

func TestEffortAloneListsEffortByBrainToo(t *testing.T) {
	r := newEffortRig(t, &fakeBrain{}, &fakeBrain{}, false)
	r.run(r.enter("/effort"))
	if want := "role build: effort high; alpha minimal; beta low"; !strings.Contains(r.text(), want) {
		t.Errorf("lacks %q:\n%s", want, r.text())
	}
}
