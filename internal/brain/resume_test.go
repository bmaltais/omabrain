package brain

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// grokRecord is the record of a turn after a round: the answers are what the
// fake grok really said, which the saved session must be the same as.
func grokRecord(msgs []Message, r Reply, n int) []Message {
	return append(append([]Message{}, msgs...), Message{Role: Assistant, Text: r.Text}, Message{Role: User, Text: "results " + string(rune('0'+n))})
}

func grokLive(msgs []Message) Request {
	return Request{System: "SYS", Messages: msgs, Model: "grok-4.7", Effort: "low", Session: "s"}
}

// argvWords returns the words after "-s" or "-r" of the recorded command lines.
func sessionWords(t *testing.T, rec string) (flags, ids []string) {
	t.Helper()
	for _, line := range recorded(t, rec, "argv") {
		words := strings.Fields(line)
		for i, w := range words {
			if (w == "-s" || w == "-r") && i+1 < len(words) {
				flags, ids = append(flags, w), append(ids, words[i+1])
			}
		}
	}
	return flags, ids
}

func TestGrokKeepsItsSessionAcrossRoundsAndSendsOnlyTheNewMessages(t *testing.T) {
	t.Setenv("GROK_HOME", t.TempDir())
	exe, rec := grokFake(t, "v", nil)
	b := newGrok(t, exe)
	t.Cleanup(func() { b.Release("s") })
	msgs := turnMsgs(1)
	for n := 1; n <= 3; n++ {
		r := ask(t, b, grokLive(msgs))
		msgs = grokRecord(msgs, r, n)
		if wantFresh := map[int]int{1: 0, 2: 1, 3: 1}[n]; r.Fresh != wantFresh || r.Replayed {
			t.Errorf("round %d: fresh=%d replayed=%v", n, r.Fresh, r.Replayed)
		}
	}
	flags, ids := sessionWords(t, rec)
	if strings.Join(flags, " ") != "-s -r -r" || len(ids) != 3 || ids[0] != ids[1] || ids[1] != ids[2] || len(ids[0]) != 36 {
		t.Errorf("session flags %v ids %v, want -s <uuid> then -r <the same uuid>", flags, ids)
	}
	rounds := promptRounds(t, rec)
	if len(rounds) != 3 || !strings.Contains(rounds[0], "request") || strings.Contains(rounds[1], "request") || !strings.Contains(rounds[1], "results 1") || strings.Contains(rounds[2], "results 1") || !strings.Contains(rounds[2], "results 2") {
		t.Errorf("prompts = %q, want the first round's, then only each round's new message", rounds)
	}
	if got := recorded(t, rec, "markers"); strings.Join(got, " ") != "new kept kept" {
		t.Errorf("the private home across rounds = %v, want one folder that lives through the turn", got)
	}
	cwds := recorded(t, rec, "cwds")
	if cwds[0] != cwds[1] || cwds[1] != cwds[2] {
		t.Errorf("the call folder changed between rounds: %v", cwds)
	}
	if _, err := os.Stat(cwds[0]); err != nil || b.Sessions() != 1 || !b.Holds("s") {
		t.Errorf("the folder must live until the turn ends: %v, sessions %d", err, b.Sessions())
	}
	b.Release("s")
	if _, err := os.Stat(cwds[0]); !os.IsNotExist(err) || b.Holds("s") {
		t.Errorf("Release must remove the folder: %v", err)
	}
}

func TestGrokContinuesAcrossTerminalRequestsAndReplaysAfterRestart(t *testing.T) {
	t.Setenv("GROK_HOME", t.TempDir())
	exe, rec := grokFake(t, "v", nil)
	b := newGrok(t, exe)
	t.Cleanup(func() { b.Release("s") })

	first := grokLive([]Message{{Role: User, Text: "first request"}})
	firstReply := ask(t, b, first)
	secondMessages := []Message{
		{Role: User, Text: "first request"},
		{Role: Assistant, Text: NoAnswer(firstReply.Text)},
		{Role: User, Text: "second request"},
	}
	second := grokLive(secondMessages)
	second.Continuation = true
	second.Delta = []Message{{Role: User, Text: "second request"}}
	secondReply := ask(t, b, second)
	if secondReply.Replayed || secondReply.Fresh != 1 {
		t.Errorf("continued reply: Replayed=%v Fresh=%d", secondReply.Replayed, secondReply.Fresh)
	}
	if got := promptRounds(t, rec); len(got) != 2 || strings.Contains(got[1], "first request") || !strings.Contains(got[1], "second request") {
		t.Errorf("grok prompts = %q, want only the second request in round two", got)
	}

	b.Release("s")
	thirdMessages := append(slices.Clone(secondMessages),
		Message{Role: Assistant, Text: NoAnswer(secondReply.Text)},
		Message{Role: User, Text: "third request"})
	third := grokLive(thirdMessages)
	third.Continuation = true
	third.Delta = []Message{{Role: User, Text: "third request"}}
	if r := ask(t, b, third); !r.Replayed || r.Fresh != 0 {
		t.Errorf("restarted reply: Replayed=%v Fresh=%d", r.Replayed, r.Fresh)
	}
	prompts := promptRounds(t, rec)
	if len(prompts) != 3 || !strings.Contains(prompts[2], "first request") ||
		!strings.Contains(prompts[2], "second request") || !strings.Contains(prompts[2], "third request") {
		t.Errorf("restart prompt = %q, want the record replayed", prompts)
	}
}

func TestGrokRestartsASessionWithTheWholeRecordWhenItIsPruned(t *testing.T) {
	t.Setenv("GROK_HOME", t.TempDir())
	exe, rec := grokFake(t, "v", nil)
	b := newGrok(t, exe)
	t.Cleanup(func() { b.Release("s") })
	msgs := turnMsgs(1)
	r := ask(t, b, grokLive(msgs))
	msgs = grokRecord(msgs, r, 1)
	r = ask(t, b, grokLive(msgs))
	msgs = grokRecord(msgs, r, 2)
	cwds := recorded(t, rec, "cwds")
	pruned := slices.Clone(msgs)
	pruned[1].Text = "an older answer, cut"
	r = ask(t, b, grokLive(pruned))
	if !r.Replayed || r.Fresh != 0 {
		t.Errorf("reply = %+v, want a replay", r)
	}
	flags, ids := sessionWords(t, rec)
	if strings.Join(flags, " ") != "-s -r -s" || ids[2] == ids[0] {
		t.Errorf("flags %v ids %v, want a new session after the prune", flags, ids)
	}
	rounds := promptRounds(t, rec)
	if last := rounds[len(rounds)-1]; !strings.Contains(last, "request") || !strings.Contains(last, "an older answer, cut") || !strings.Contains(last, "Earlier in this conversation") {
		t.Errorf("the prompt after a prune = %q, want the whole record", last)
	}
	if _, err := os.Stat(cwds[0]); !os.IsNotExist(err) {
		t.Errorf("the old session's folder must be removed: %v", err)
	}
	if got := recorded(t, rec, "markers"); strings.Join(got, " ") != "new kept new" {
		t.Errorf("markers = %v, want a new folder after the prune", got)
	}
}

func TestGrokRemovesItsSessionFolderWhenACallFails(t *testing.T) {
	t.Setenv("GROK_HOME", t.TempDir())
	exe, rec := grokFake(t, "v", map[string]string{"BOOM": "grok-error.jsonl"})
	b := newGrok(t, exe)
	msgs := turnMsgs(1)
	r := ask(t, b, grokLive(msgs))
	cwds := recorded(t, rec, "cwds")
	msgs = grokRecord(msgs, r, 1)
	msgs[len(msgs)-1].Text = "BOOM"
	if _, err := b.Ask(t.Context(), grokLive(msgs)); err == nil {
		t.Fatal("want the failure")
	}
	if _, err := os.Stat(cwds[0]); !os.IsNotExist(err) || b.Holds("s") {
		t.Errorf("a failed call must remove the session: %v", err)
	}
}

func TestACallWithNoSessionLeavesNoFolderBehind(t *testing.T) {
	t.Setenv("GROK_HOME", t.TempDir())
	exe, rec := grokFake(t, "v", nil)
	b := newGrok(t, exe)
	ask(t, b, Single("SYS", "hi"))
	flags, _ := sessionWords(t, rec)
	cwds := recorded(t, rec, "cwds")
	if len(flags) != 0 || b.Holds("") {
		t.Errorf("a call with no session must not name one: %v", flags)
	}
	if _, err := os.Stat(cwds[0]); !os.IsNotExist(err) {
		t.Errorf("the folder is left behind: %v", err)
	}
}

// promptRounds returns the prompt file of each round, in order.
func promptRounds(t *testing.T, rec string) []string {
	t.Helper()
	parts := strings.Split(string(mustRead(t, filepath.Join(rec, "prompts"))), "----\n")
	return parts[:len(parts)-1]
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
