package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestOutOfScope(t *testing.T) {
	got := OutOfScope([]string{"a.go", "docs/x.md", "internal/term/hangup.go"}, []string{"a.go", "docs/"})
	if !reflect.DeepEqual(got, []string{"internal/term/hangup.go"}) {
		t.Errorf("got %v", got)
	}
}

func TestLostTests(t *testing.T) {
	base := TestNames("func TestA(t *testing.T) {}\nfunc TestB(t *testing.T) {}\nfunc helper() {}\n")
	now := TestNames("func TestB(t *testing.T) {}\n")
	if got := Lost(base, now); !reflect.DeepEqual(got, []string{"TestA"}) {
		t.Errorf("got %v", got)
	}
}

func TestParseServer(t *testing.T) {
	log := `Dec 17 [tensorfold] done chatcmpl-1 prompt=1000 cached=600 thinking=True effort=low tokens=100 ttft=2.0 decode=2.0 elapsed=4.5 queued=0.000 tok/s=50
Dec 17 [tensorfold] 127.0.0.1 "GET /health HTTP/1.1" 200
Dec 17 [tensorfold] done chatcmpl-2 prompt=1000 cached=1000 effort=low tokens=300 ttft=1.0 decode=4.0 elapsed=5.5`
	s := ParseServer(log)
	if s.Calls != 2 || s.Prompt != 2000 || s.Cached != 1600 || s.Tokens != 400 || s.Efforts != "low" {
		t.Fatalf("%+v", s)
	}
	if s.OutTokS != float64(400)/6 || s.PromptTokS != float64(400)/3 || s.CacheHit != 0.8 {
		t.Errorf("%+v", s)
	}
}

func TestBriefHasTheParts(t *testing.T) {
	b := Task{Request: "do x", Scope: []string{"a.go"}, Steps: []string{"one", "two"}, Accept: "scripts/check.sh"}.Brief()
	for _, want := range []string{"do x", "- a.go", "2. two", "`scripts/check.sh`", "edit, not write"} {
		if !strings.Contains(b, want) {
			t.Errorf("brief lacks %q:\n%s", want, b)
		}
	}
}

func TestRunKind(t *testing.T) {
	rows := []struct {
		name string
		r    Run
		want string
	}{
		{"pass", Run{CheckOK: true, HiddenOK: true}, "pass"},
		{"empty at the cap", Run{Error: `brain x gave a bad answer: empty answer (finish "length", 16384 tokens out)`}, "format"},
		{"invalid after repairs", Run{Error: "the brain's answer stayed invalid after the repairs: unexpected EOF"}, "format"},
		{"valid turns, wrong work", Run{CheckOK: true, Stop: "done"}, "work"},
		{"loop guard", Run{Error: "repeated the same actions"}, "work"},
	}
	for _, c := range rows {
		if got := c.r.Kind(); got != c.want {
			t.Errorf("%s: Kind() = %q, want %q", c.name, got, c.want)
		}
	}
}
