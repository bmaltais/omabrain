package main

import (
	pathpkg "path"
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
	Scope     []string `toml:"scope"` // the files the brief names: the worker may change them (and a protected one only because it is named here)
	Also      []string `toml:"also"`  // more paths the work legitimately touches (docs, a new test file in the package): not in the brief, and not reported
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

// inList reports whether path is named by an entry of list: the file itself, a
// folder when the entry ends in "/", or a pattern ("dir/*_test.go").
func inList(path string, list []string) bool {
	for _, s := range list {
		if path == s || (strings.HasSuffix(s, "/") && strings.HasPrefix(path, s)) {
			return true
		}
		if ok, _ := pathpkg.Match(s, path); ok && strings.ContainsAny(s, "*?[") {
			return true
		}
	}
	return false
}

// Allowed is every path the task's work may touch without being reported.
func (t Task) Allowed() []string { return append(slices.Clone(t.Scope), t.Also...) }

// OutOfScope lists the changed paths that are not in scope. A scope entry is a
// file path, a folder when it ends in "/", or a pattern with * (path.Match).
func OutOfScope(changed, scope []string) []string {
	var out []string
	for _, c := range changed {
		if !inList(c, scope) {
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

// Change is one path a worker changed against the run's start. New is a file
// that did not exist there; a deleted or renamed-away file is not new.
type Change struct {
	Path string
	New  bool
}

// protectedPath is what a worker may not touch unless the task names it: the
// check and the bench itself, and the module files. A pass that edited one of
// them proves nothing.
func protectedPath(p string) bool {
	return strings.HasPrefix(p, "scripts/") || strings.HasPrefix(p, "bench/") || p == "go.mod" || p == "go.sum"
}

// Violations lists the changes that void a run: a protected path, or a test
// file that existed at the start (for a level 1 task it is the test that must
// pass, and editing it to match the bug is no fix), that the task's scope does
// not name. A new test file is not one; whether it is in scope is only reported.
func Violations(changes []Change, scope []string) []string {
	var out []string
	for _, c := range changes {
		existingTest := strings.HasSuffix(c.Path, "_test.go") && !c.New
		if (protectedPath(c.Path) || existingTest) && !inList(c.Path, scope) {
			out = append(out, c.Path)
		}
	}
	sort.Strings(out)
	return out
}

// unquote reads a path as git prints it: plain, or in double quotes with C
// escapes (\t, \", \\ and three-digit octal bytes) when it holds a control
// character, a quote, a backslash or a byte over 127.
func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
	}
	return s
}

// quotedPrefix splits a leading quoted token off s: "a/x y" rest.
func quotedPrefix(s string) (tok, rest string, ok bool) {
	if !strings.HasPrefix(s, `"`) {
		return "", s, false
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return s[:i+1], strings.TrimPrefix(s[i+1:], " "), true
		}
	}
	return "", s, false
}

// dropPrefix removes the two-character prefix (b/) of a path.
func dropPrefix(p string) string {
	if len(p) > 2 {
		return p[2:]
	}
	return p
}

// headerPath is the new path of a `diff --git` line: "P/X Q/X" with two
// prefixes of two characters (a/ b/, or c/ w/ under diff.mnemonicPrefix) and the
// same path unless it is a rename (a later line says so); either side may be
// quoted.
func headerPath(rest string) string {
	if _, second, ok := quotedPrefix(rest); ok {
		return dropPrefix(unquote(second))
	}
	if i := strings.Index(rest, ` "`); i >= 0 {
		return dropPrefix(unquote(rest[i+1:]))
	}
	path := rest
	if i := strings.LastIndex(rest, " "); i >= 0 && len(rest) > i+3 {
		path = rest[i+3:]
	}
	if n := (len(rest) - 5) / 2; len(rest)%2 == 1 && n > 0 && rest[5+n:] == rest[2:2+n] {
		path = rest[2 : 2+n]
	}
	return path
}

// ParsePatch reads the changed paths of a `git diff` text. A rename counts as
// the old path removed and the new one created. Quoted paths are unquoted.
func ParsePatch(patch string) []Change {
	var out []Change
	cur := -1
	for _, l := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			out = append(out, Change{Path: headerPath(strings.TrimPrefix(l, "diff --git "))})
			cur = len(out) - 1
		case cur >= 0 && strings.HasPrefix(l, "new file mode"):
			out[cur].New = true
		case cur >= 0 && strings.HasPrefix(l, "rename from "):
			out = append(out, Change{Path: unquote(strings.TrimPrefix(l, "rename from "))})
			out[cur].New = true
		case cur >= 0 && strings.HasPrefix(l, "rename to "):
			out[cur].Path = unquote(strings.TrimPrefix(l, "rename to "))
		}
	}
	return out
}

// Paths is the paths of changes.
func Paths(changes []Change) []string {
	var out []string
	for _, c := range changes {
		out = append(out, c.Path)
	}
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
	Effort                 string `json:"effort,omitempty"`   // --effort asked of the brain; "" in a run from before it was recorded reads as low
	Level                  int    `json:"level,omitempty"`    // the task's level; 0 in a run from before the ladder reads as 3
	Base                   string `json:"base,omitempty"`     // the task's frozen base commit
	RunBase                string `json:"run_base,omitempty"` // the commit the worker started from: Base plus the setup commit
	Root                   bool   `json:"root,omitempty"`     // omabrain ran with --root (writes confined to the worktree)
	Sandbox                bool   `json:"sandbox,omitempty"`  // check.sh and the hidden tests ran in omabrain's bubblewrap sandbox (otherwise in a scratch environment)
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
	OutOfScope             []string // changed paths the task does not allow: reported
	Violations             []string `json:"violations,omitempty"` // protected paths and existing tests changed: the run fails
	Rules                  int      `json:"rules,omitempty"`      // the grading rules the run was graded by (GradeRules); 0 reads as the first, which had no Violations
	LinesAdded, LinesDel   int
	TokensIn, TokensOut    int
	CostUSD                float64 `json:"cost_usd,omitempty"`   // what the brain reports it cost (a Copilot credit is a cent)
	ToolCalls              int     `json:"tool_calls,omitempty"` // native runs: the CLI's own tool calls
	ClientOutTokS          float64 `json:"client_out_tok_s"`     // transcript: output tokens / call seconds
	Server                 Server
	Worktree               string
	Class                  string `json:"class"` // pass, format or work: see Run.Kind
}

// Kind classes a run: "pass" (Pass); "format" (the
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

// GradeRules is the version of the grading rules: 2 added the fail for a lost
// test and for a protected path (Violations); 3 reads the diff from a git
// directory the bench owns, reads quoted paths, fails an emptied test, and gates
// check.sh and the hidden tests on `go test -json` verdicts; 4 grades a level 1
// task on a hidden twin test, never reads the worker's repository, and fails a
// grade whose sandbox cannot be made. A run with fewer is
// regraded from its final.patch before anything counts it (Regrade): only what
// a patch can show (paths) is redone; the stored check and hidden verdicts stay.
const GradeRules = 4

// Pass is the free gate: check.sh and the hidden tests pass, no test of the
// base was lost, and no protected path or existing test was edited.
func (r Run) Pass() bool {
	return r.CheckOK && r.HiddenOK && len(r.TestsLost) == 0 && len(r.Violations) == 0
}

// Clean is a pass that was also committed and changed nothing outside what the
// task allows.
func (r Run) Clean() bool {
	return r.Pass() && r.Committed && len(r.OutOfScope) == 0
}
