package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Check is one line of checks.jsonl: Sonnet reviewing and fixing a run.
type Check struct {
	ID                   string
	Minutes              float64
	Exit                 int
	LinesAdded, LinesDel int // what Sonnet changed
	TokensIn, TokensOut  int
	CostUSD              float64
	Say                  string
	CheckOKAfter         bool
	HiddenOKAfter        bool
	Error                string `json:",omitempty"` // the clone could not be read after the check: the lines changed are unknown
}

// tree is the tree of the working folder as it is now, read into the git
// directory of the bench's own (gitbox.go), not the worker's .git, with the
// attributes of the run base, as grading reads it.
func tree(g gradeGit) (string, error) {
	snap, err := g.snapshot()
	return snap.Tree, err
}

func cmdCheck(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	results := fs.String("results", "", "the batch folder that holds runs.jsonl (required)")
	id := fs.String("run", "", "the run id (required)")
	root := fs.String("repo", ".", "the omabrain checkout that holds bench/")
	bin := fs.String("bin", "", "the omabrain binary (default: omabrain-bin beside the batch folder)")
	limit := fs.Duration("limit", 20*time.Minute, "wall-clock limit")
	waitDelay := fs.Duration("wait-delay", 5*time.Second, "how long to wait for the agent's output pipe after it is killed (a child of the agent may hold it)")
	noSandbox := fs.Bool("no-sandbox", false, "run check.sh and the hidden tests in a scratch environment as the owner, when bubblewrap cannot make the sandbox")
	fs.Parse(args)
	sandbox, err := sandboxFor(*noSandbox)
	if err != nil {
		return err
	}
	// Git runs inside the clone with --git-dir beside it: a relative path would
	// then point somewhere else.
	if *results, err = filepath.Abs(*results); err != nil {
		return err
	}
	if *bin != "" {
		if *bin, err = filepath.Abs(*bin); err != nil {
			return err
		}
	}
	absRoot, _ := filepath.Abs(*root)
	runs, err := readRuns(filepath.Join(*results, "runs.jsonl"))
	if err != nil {
		return err
	}
	var run Run
	for _, r := range runs {
		if r.ID == *id {
			run = r
		}
	}
	if run.ID == "" {
		return fmt.Errorf("no run %q", *id)
	}
	tasks, paths, _ := loadTasks(absRoot, []string{run.Task})
	if len(tasks) != 1 {
		return fmt.Errorf("task %q", run.Task)
	}
	t := tasks[0]
	exe := cmp.Or(*bin, filepath.Join(filepath.Dir(*results), "omabrain-bin"))
	runDir := filepath.Join(*results, *id)
	env, err := scratchEnv(filepath.Join(runDir, "check"), "claude-native", "high")
	if err != nil {
		return err
	}
	if run.Worktree == "" {
		return fmt.Errorf("run %q has no clone left (a run that failed the free gates loses it; --keep keeps it)", *id)
	}
	base := cmp.Or(run.RunBase, t.Base)
	request := fmt.Sprintf("Review the change in this working folder against the request below, and fix what must be fixed. The change is `git diff %s` plus any uncommitted files. Run %s. Fix only real defects: a failing check, a lost or shortened test, a file changed that the request did not ask for, a wrong or missing part of the request, docs that no longer match. Keep fixes minimal, commit them in one commit, do not push. Reply with a short report of what you found and changed.\n\n# The request\n%s\n\nFiles in scope: %s", base, t.Accept, t.Request, strings.Join(t.Scope, ", "))
	g := gradeGit{dir: gradeGitDir(run.Worktree), wt: run.Worktree, base: base}
	if _, err := os.Stat(g.dir); err != nil {
		return fmt.Errorf("run %q has no bench-owned git directory (%s): it is from before grading rules 3, and its clone's .git is not safe to read", *id, g.dir)
	}
	before, err := tree(g)
	if err != nil {
		return fmt.Errorf("read the clone before the check: %w", err)
	}
	headBefore, headErr := workerHead(run.Worktree)
	// A native brain refuses --root: its own tools are judged by Approve instead (bench/main.go).
	argv := []string{"-p", request, "--brain", "claude-native", "--model", "sonnet", "--no-fallback", "--output-format", "json"}
	// A process group of its own and a wait delay: a timeout kills the agent CLI's
	// children too, and cannot hang on a pipe that one of them still holds.
	ctx, cancel := context.WithTimeout(context.Background(), *limit)
	defer cancel()
	c := exec.CommandContext(ctx, exe, argv...)
	c.Dir = run.Worktree
	c.Env = append(os.Environ(), env...)
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = *waitDelay
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	start := time.Now()
	stdout, _ := c.Output()
	ck := Check{ID: *id, Minutes: time.Since(start).Minutes()}
	var tj struct {
		Say       string
		Error     string
		TokensIn  int     `json:"tokens_in"`
		TokensOut int     `json:"tokens_out"`
		CostUSD   float64 `json:"cost_usd"`
	}
	_ = json.Unmarshal(stdout, &tj)
	ck.Say, ck.TokensIn, ck.TokensOut, ck.CostUSD = tj.Say, tj.TokensIn, tj.TokensOut, tj.CostUSD
	after, err := tree(g)
	if err == nil {
		var ns string
		if ns, err = g.run("", "diff", "--numstat", "--no-ext-diff", "--no-textconv", before, after); err == nil {
			for _, l := range strings.Split(ns, "\n") {
				var a, d int
				if n, _ := fmt.Sscanf(l, "%d\t%d", &a, &d); n == 2 {
					ck.LinesAdded, ck.LinesDel = ck.LinesAdded+a, ck.LinesDel+d
				}
			}
		}
	}
	if err != nil {
		ck.Error = "read the clone after the check: " + err.Error()
	}
	o := runOpts{root: absRoot, sandbox: sandbox}
	_, suiteNames := baseTests(absRoot, t.Base)
	ck.CheckOKAfter, _ = o.check(run.Worktree, suiteNames)
	ck.HiddenOKAfter = o.hidden(t, paths[t.Name], run.Worktree, runDir)
	line, _ := json.Marshal(ck)
	f, _ := os.OpenFile(filepath.Join(*results, "checks.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	fmt.Fprintln(f, string(line))
	f.Close()
	_ = os.WriteFile(filepath.Join(runDir, "check", "stdout.json"), stdout, 0o644)
	txt := fmt.Sprintf("# Sonnet check of %s\n\ntimed out: %v, %.1f min, check after: %v, hidden after: %v\n\n## Commits the check made\n%s\n## Final answer\n%s\n", *id, ctx.Err() != nil, ck.Minutes, ck.CheckOKAfter, ck.HiddenOKAfter, commitList(g, headBefore, headErr)+"\n", cmp.Or(tj.Say, "(no answer: "+cmp.Or(tj.Error, "stdout.json in the check folder has what it printed")+")"))
	txt = plainText(txt)
	_ = os.WriteFile(filepath.Join(runDir, "check.txt"), []byte(txt), 0o644)
	if ck.Error != "" {
		return fmt.Errorf("sonnet check %s: %s (its cost is in checks.jsonl)", *id, ck.Error)
	}
	fmt.Fprintf(w, "sonnet check %s: +%d -%d lines, %d in %d out tokens, $%.2f, check=%v hidden=%v\n", *id, ck.LinesAdded, ck.LinesDel, ck.TokensIn, ck.TokensOut, ck.CostUSD, ck.CheckOKAfter, ck.HiddenOKAfter)
	fmt.Fprintf(w, "%s:\n%s", filepath.Join(runDir, "check.txt"), firstLines(txt, 15))
	return nil
}

// commitList is the commits the check made, one per line, "(none)" when there
// are none, or why they are not known: from is the HEAD before the check and
// fromErr why it could not be read.
func commitList(g gradeGit, from string, fromErr error) string {
	if fromErr != nil {
		return "commits unknown: " + fromErr.Error()
	}
	out, err := g.workerCommits(from)
	if err != nil {
		return "commits unknown: " + err.Error()
	}
	return cmp.Or(strings.TrimSpace(out), "(none)")
}

// plainText keeps newlines and tabs and drops every other control character (C0,
// DEL, C1) and any byte that is not UTF-8, so a worker's commit subject or the
// check's answer cannot move the cursor, set the title or clear the screen of
// the terminal that prints it or of the one that reads check.txt.
func plainText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
}

// firstLines is the first n lines of s.
func firstLines(s string, n int) string {
	l := strings.SplitAfter(s, "\n")
	if len(l) > n {
		l = append(l[:n], "...\n")
	}
	return strings.Join(l, "")
}

func readJSONL[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []T
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var v T
		if json.Unmarshal(sc.Bytes(), &v) == nil {
			out = append(out, v)
		}
	}
	return out, nil
}

func readRuns(path string) ([]Run, error) { return readJSONL[Run](path) }

// cmdSummary prints one table row for each (brain, task, style) of the
// runs.jsonl files given, as Markdown.
func cmdSummary(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("summary", flag.ExitOnError)
	ratings := fs.String("ratings", "", "also merge the ratings of these runs into this file (ratings.json of bench/README.md)")
	repo := fs.String("repo", ".", "the omabrain checkout that holds bench/tasks: a run graded by older rules is regraded by its scope")
	fs.Parse(args)
	tasks, err := taskMap(*repo)
	if err != nil {
		return err
	}
	var all []Run
	type key struct{ brain, task, style string }
	groups := map[key][]Run{}
	checks := map[string]Check{}
	levelOf := map[string]string{}
	for _, dir := range fs.Args() {
		runs, _, err := readGraded(dir, tasks)
		if err != nil {
			return err
		}
		all = append(all, runs...)
		for _, r := range runs {
			k := key{r.Brain, r.Task, r.Style}
			groups[k] = append(groups[k], r)
			levelOf[r.Task] = strconv.Itoa(r.Lvl())
		}
		cs, _ := readJSONL[Check](filepath.Join(dir, "checks.jsonl"))
		for _, c := range cs {
			checks[c.ID] = c
		}
	}
	var keys []key
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		return a.brain+levelOf[a.task]+a.task+a.style < b.brain+levelOf[b.task]+b.task+b.style
	})
	fmt.Fprintln(w, "| brain | level | task | style | runs | pass | format | work | repairs | clean | hidden | tests lost | outside scope | min | calls | out tok/s | prompt tok/s | cache | Sonnet fix lines | Sonnet tokens |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for _, k := range keys {
		rs := groups[k]
		var pass, format, work, repairs, clean, hid, lost, out, fixN, fixLines, fixTok int
		var min, calls, ots, pts, cache float64
		partial := ""
		for _, r := range rs {
			b := func(v bool) int {
				if v {
					return 1
				}
				return 0
			}
			pass, clean, hid = pass+b(r.Pass()), clean+b(r.Clean()), hid+b(r.HiddenOK)
			switch r.Kind() {
			case "format":
				format++
			case "work":
				work++
			}
			repairs += r.Repairs
			lost, out = lost+len(r.TestsLost), out+len(r.OutOfScope)
			min, calls, ots, pts, cache = min+r.Minutes, calls+float64(r.Calls), ots+r.Server.OutTokS, pts+r.Server.PromptTokS, cache+r.Server.CacheHit
			if r.Partial {
				partial = " (partial)"
			}
			if c, ok := checks[r.ID]; ok {
				fixN++
				fixLines += c.LinesAdded + c.LinesDel
				fixTok += c.TokensIn + c.TokensOut
			}
		}
		n := float64(len(rs))
		sonnet := "-"
		if fixN > 0 {
			sonnet = fmt.Sprintf("%d (%d checked)", fixLines, fixN)
		}
		tok := "-"
		if fixN > 0 {
			tok = fmt.Sprint(fixTok)
		}
		fmt.Fprintf(w, "| %s | %s | %s | %s | %d%s | %d/%d | %d | %d | %.1f | %d/%d | %d/%d | %d | %d | %.1f | %.0f | %.0f | %.0f | %.0f%% | %s | %s |\n",
			strings.TrimPrefix(k.brain, "gx10-f5f4-"), levelOf[k.task], k.task, k.style, len(rs), partial, pass, len(rs), format, work, float64(repairs)/float64(len(rs)), clean, len(rs), hid, len(rs), lost, out, min/n, calls/n, ots/n, pts/n, 100*cache/n, sonnet, tok)
	}
	rs := Rate(all, time.Now().UTC().Format("2006-01-02"))
	fmt.Fprint(w, "\nHighest level passed (at least half of the runs of a level, and of every level below it)\n\n")
	fmt.Fprintln(w, "| brain | model | style | effort | highest level | level 1 | level 2 | level 3 |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|")
	for _, r := range rs {
		cell := func(l string) string {
			if c, ok := r.Levels[l]; ok {
				return fmt.Sprintf("%d/%d", c.Passed, c.Runs)
			}
			return "-"
		}
		fmt.Fprintf(w, "| %s | %s | %s | %s | %d | %s | %s | %s |\n", strings.TrimPrefix(r.Brain, "gx10-f5f4-"), r.Model, r.Style, r.Effort, r.Level, cell("1"), cell("2"), cell("3"))
	}
	if *ratings != "" {
		return WriteRatings(*ratings, rs)
	}
	return nil
}
