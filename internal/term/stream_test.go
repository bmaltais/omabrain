package term

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func liveView(r *rig) string { return ansi.Strip(r.m.View().Content) }

func TestTheSayGrowsInTheLiveAreaThenTheRoundReplacesIt(t *testing.T) {
	r := newRig(t, &fakeBrain{replies: []string{`{"say":"one two three"}`}})
	r.update(tea.WindowSizeMsg{Width: 100, Height: 30})
	cmd := r.enter("please go")
	printed := len(r.printed)
	r.update(sayMsg{"one two"})
	if v := liveView(r); !strings.Contains(v, "● one two") || strings.Contains(v, "three") {
		t.Errorf("first piece:\n%s", v)
	}
	r.update(sayMsg{"one two three"})
	if v := liveView(r); !strings.Contains(v, "● one two three") {
		t.Errorf("grown:\n%s", v)
	}
	if len(r.printed) > printed {
		t.Errorf("streaming printed to the scrollback: %q", r.printed[printed:])
	}
	r.run(cmd)
	if v := liveView(r); strings.Contains(v, "one two three") {
		t.Errorf("the live area keeps the text after the turn:\n%s", v)
	}
	if !strings.Contains(r.flat(), "● one two three") {
		t.Errorf("the round is not printed: %q", r.text())
	}
}

func TestABrainThatStreamsSendsTheSayAsItGrows(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"hello world"}`}, chunks: []string{`{"say":"hel`, `lo wor`, `ld"}`}}
	r := newRig(t, b)
	var said []string
	inner := r.m.send
	r.m.send = func(msg tea.Msg) {
		if s, ok := msg.(sayMsg); ok {
			said = append(said, s.text)
		}
		inner(msg)
	}
	r.run(r.enter("please go"))
	if want := []string{"hel", "hello wor", "hello world"}; !slices.Equal(said, want) {
		t.Errorf("said %q, want %q", said, want)
	}
}

func TestThinkingIsHiddenUntilSlashThinking(t *testing.T) {
	b := &fakeBrain{replies: []string{`{"say":"done"}`, `{"say":"done"}`}, chunks: []string{`{"say":"done"}`}, thought: []string{"pondering ", "deeply"}}
	r := newRig(t, b)
	r.update(tea.WindowSizeMsg{Width: 200, Height: 30}) // wide: the scratch folder's name is long
	r.run(r.enter("please go"))
	if strings.Contains(r.text(), "pondering") || b.seen[0].Thinking {
		t.Errorf("thinking shown or asked for by default: %v, %q", b.seen[0].Thinking, r.text())
	}
	if strings.Contains(liveView(r), "thinking") {
		t.Errorf("the status line tells thinking while it is off:\n%s", liveView(r))
	}
	r.run(r.enter("/thinking"))
	if !r.m.thinking || !strings.Contains(r.flat(), "thinking is shown") {
		t.Errorf("/thinking: on = %v, printed %q", r.m.thinking, r.flat())
	}
	if !strings.Contains(liveView(r), "thinking") {
		t.Errorf("the status line does not tell thinking is on:\n%s", liveView(r))
	}
	cmd := r.enter("please go again")
	r.update(thinkMsg{"mid "})
	if v := liveView(r); !strings.Contains(v, "▎ mid") {
		t.Errorf("thinking not in the live area:\n%s", v)
	}
	r.run(cmd)
	if !b.seen[1].Thinking {
		t.Error("the second request did not ask for thinking")
	}
	if !strings.Contains(r.flat(), "pondering deeply") {
		t.Errorf("thinking is not kept above the round: %q", r.flat())
	}
	if strings.Contains(liveView(r), "pondering") {
		t.Errorf("the live area keeps thinking after the turn:\n%s", liveView(r))
	}
	r.run(r.enter("/thinking"))
	if r.m.thinking || !strings.Contains(r.flat(), "thinking is hidden") {
		t.Errorf("second /thinking: on = %v", r.m.thinking)
	}
}

func TestStreamedTextIsIgnoredOutsideATurn(t *testing.T) {
	r := newRig(t, &fakeBrain{})
	r.m.thinking = true
	r.update(sayMsg{"late"})
	r.update(thinkMsg{"late"})
	if r.m.liveSay != "" || r.m.liveThink != "" {
		t.Errorf("kept %q %q", r.m.liveSay, r.m.liveThink)
	}
}
