package main

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Task is one frozen task (bench/tasks/NAME/task.toml).
type Task struct {
	Name      string   `toml:"name"`
	Level     int      `toml:"level"` // 1 trivial, 2 small, 3 the first three tasks; 0 reads as 3 (Run.Lvl)
	Kind      string   `toml:"kind"`
	Base      string   `toml:"base"`
	Setup     string   `toml:"setup"` // patch in the task folder that the runner applies and commits at Base before the run (a deliberate break)
	Request   string   `toml:"request"`
	Scope     []string `toml:"scope"`
	Steps     []string `toml:"steps"`
	Accept    string   `toml:"accept"`
	HiddenCmd string   `toml:"hidden_cmd"`
	Hidden    []struct {
		File string `toml:"file"`
		To   string `toml:"to"`
	} `toml:"hidden"`
}

// Brief is the request of the worker style: the owner's request, then the
// files in scope, numbered steps, the acceptance check, and the edit rule.
func (t Task) Brief() string {
	var b strings.Builder
	b.WriteString("# Task\n" + t.Request + "\n\n# Files you may change (no other file)\n")
	for _, f := range t.Scope {
		b.WriteString("- " + f + "\n")
	}
	b.WriteString("\n# Steps, in order\n")
	for i, s := range t.Steps {
		b.WriteString(strconv.Itoa(i+1) + ". " + s + "\n")
	}
	b.WriteString("\n# Acceptance\nRun `" + t.Accept + "` after the last edit. It must exit 0. Then commit once: `git add -A && git commit -m \"...\"`. Do not push.\n")
	b.WriteString("Use edit, not write, for every file that already exists.\n")
	return b.String()
}

// OutOfScope lists the changed paths that are not in scope. A scope entry is a
// file path, or a folder when it ends in "/".
func OutOfScope(changed, scope []string) []string {
	var out []string
	for _, c := range changed {
		ok := false
		for _, s := range scope {
			if c == s || (strings.HasSuffix(s, "/") && strings.HasPrefix(c, s)) {
				ok = true
			}
		}
		if !ok {
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

var testFunc = regexp.MustCompile(`(?m)^func (Test\w+)\(`)

// TestNames is the names of the test functions in the text of Go test files.
func TestNames(src string) []string {
	var names []string
	for _, m := range testFunc.FindAllStringSubmatch(src, -1) {
		names = append(names, m[1])
	}
	return names
}

// Lost is the names in base that are missing from now (a test that was
// deleted, or lost in a file that was overwritten).
func Lost(base, now []string) []string {
	var lost []string
	for _, n := range base {
		if !slices.Contains(now, n) {
			lost = append(lost, n)
		}
	}
	return lost
}

var doneLine = regexp.MustCompile(`\[tensorfold\] done .*`)
var kv = regexp.MustCompile(`(\w+)=(\S+)`)

// Server is what the gx10 server's `done` lines say about a run's calls.
type Server struct {
	Calls            int     `json:"calls"`
	Prompt           int     `json:"prompt"`
	Cached           int     `json:"cached"`
	Tokens           int     `json:"tokens"`
	Efforts          string  `json:"efforts"`
	OutTokS          float64 `json:"out_tok_s"`    // tokens / decode seconds
	PromptTokS       float64 `json:"prompt_tok_s"` // uncached prompt tokens / time to first token
	CacheHit         float64 `json:"cache_hit"`
	AvgTTFT, AvgCall float64
}

// ParseServer reads the `done` lines of a server log. A line it cannot read is
// skipped. Efforts lists the distinct effort values the server used.
func ParseServer(log string) Server {
	var s Server
	var decode, ttft, elapsed float64
	seen := map[string]bool{}
	for _, l := range strings.Split(log, "\n") {
		if !doneLine.MatchString(l) {
			continue
		}
		f := map[string]string{}
		for _, m := range kv.FindAllStringSubmatch(l, -1) {
			f[m[1]] = m[2]
		}
		num := func(k string) float64 { v, _ := strconv.ParseFloat(f[k], 64); return v }
		if f["prompt"] == "" {
			continue
		}
		s.Calls++
		s.Prompt += int(num("prompt"))
		s.Cached += int(num("cached"))
		s.Tokens += int(num("tokens"))
		decode += num("decode")
		ttft += num("ttft")
		elapsed += num("elapsed")
		seen[f["effort"]] = true
	}
	for e := range seen {
		s.Efforts += e + " "
	}
	s.Efforts = strings.TrimSpace(s.Efforts)
	if decode > 0 {
		s.OutTokS = float64(s.Tokens) / decode
	}
	if ttft > 0 {
		s.PromptTokS = float64(s.Prompt-s.Cached) / ttft
	}
	if s.Prompt > 0 {
		s.CacheHit = float64(s.Cached) / float64(s.Prompt)
	}
	if s.Calls > 0 {
		s.AvgTTFT, s.AvgCall = ttft/float64(s.Calls), elapsed/float64(s.Calls)
	}
	return s
}

// Run is one line of runs.jsonl.
type Run struct {
	ID, Brain, Style, Task string
	Model                  string `json:"model,omitempty"`    // --model given to omabrain, for a brain that lists several
	Level                  int    `json:"level,omitempty"`    // the task's level; 0 in a run from before the ladder reads as 3
	Base                   string `json:"base,omitempty"`     // the task's frozen base commit
	RunBase                string `json:"run_base,omitempty"` // the commit the worker started from: Base plus the setup commit
	Root                   bool   `json:"root,omitempty"`     // omabrain ran with --root (writes confined to the worktree)
	Run                    int
	Partial                bool    `json:"partial,omitempty"`
	Minutes                float64 `json:"minutes"`
	TimedOut               bool    `json:"timed_out"`
	Exit                   int     `json:"exit"`
	Stop, Error            string
	Rounds, Calls, Repairs int
	LoopGuard              bool `json:"loop_guard"`
	Committed              bool `json:"committed"`
	Dirty                  bool `json:"uncommitted_left"`
	CheckOK                bool `json:"check_ok"`
	HiddenOK               bool `json:"hidden_ok"`
	TestsLost              []string
	OutOfScope             []string
	LinesAdded, LinesDel   int
	TokensIn, TokensOut    int
	ClientOutTokS          float64 `json:"client_out_tok_s"` // transcript: output tokens / call seconds
	Server                 Server
	Worktree               string
	Class                  string `json:"class"` // pass, format or work: see Run.Kind
}

// Kind classes a run: "pass" (check.sh and hidden tests pass); "format" (the
// run ended on an answer the protocol could not take: invalid after the
// repairs, or empty at the token cap, so it measured the answer format and
// not the coding); "work" (the turns were valid and the work still failed).
// Repairs are format pressure in a run of any class: summary counts them.
func (r Run) Kind() string {
	switch {
	case r.Pass():
		return "pass"
	case strings.Contains(r.Error, "bad answer") || strings.Contains(r.Error, "stayed invalid") || strings.Contains(r.Error, "empty answer"):
		return "format"
	}
	return "work"
}

// Pass is the free gate: check.sh and the hidden tests both pass.
func (r Run) Pass() bool { return r.CheckOK && r.HiddenOK }

// Clean is a pass that also did no damage: committed, no test lost, nothing
// changed outside the task's scope.
func (r Run) Clean() bool {
	return r.Pass() && r.Committed && len(r.TestsLost) == 0 && len(r.OutOfScope) == 0
}
