// Command bench runs the worker bench: omabrain -p on frozen tasks against one
// brain, graded for free (see bench/README.md). Subcommands: run, check, summary, regrade, verify.
package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/bmaltais/omabrain/internal/act"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: bench run|check|summary|regrade|verify ... (bench/README.md)")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(os.Args[2:])
	case "check":
		err = cmdCheck(os.Stdout, os.Args[2:])
	case "verify":
		err = cmdVerify(os.Args[2:])
	case "summary":
		err = cmdSummary(os.Stdout, os.Args[2:])
	case "regrade":
		err = cmdRegrade(os.Stdout, os.Args[2:])
	default:
		err = fmt.Errorf("unknown subcommand %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

// sh runs a program in dir and returns its stdout and its error.
func sh(dir string, env []string, name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.Dir = dir
	c.Env = append(os.Environ(), env...)
	out, err := c.Output()
	return string(out), err
}

// shLimit runs a command line with bash under a limit and returns the exit code.
// env is added to the environment.
func shLimit(dir string, limit time.Duration, line string, env ...string) (int, string) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c := exec.CommandContext(ctx, "bash", "-c", line)
	c.Dir = dir
	c.Env = append(os.Environ(), env...)
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := c.CombinedOutput()
	if err != nil {
		if c.ProcessState != nil {
			return c.ProcessState.ExitCode(), string(out)
		}
		return -1, string(out) + err.Error()
	}
	return 0, string(out)
}

func loadTasks(root string, names []string) ([]Task, map[string]string, error) {
	dirs, _ := filepath.Glob(filepath.Join(root, "bench", "tasks", "*", "task.toml"))
	var tasks []Task
	paths := map[string]string{}
	for _, f := range dirs {
		var t Task
		if _, err := toml.DecodeFile(f, &t); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", f, err)
		}
		if t.Level == 0 {
			t.Level = LegacyLevel
		}
		if len(names) == 0 || names[0] == "" || slices.Contains(names, t.Name) {
			tasks = append(tasks, t)
			paths[t.Name] = filepath.Dir(f)
		}
	}
	slices.SortFunc(tasks, func(a, b Task) int {
		return cmp.Or(cmp.Compare(a.Level, b.Level), strings.Compare(a.Name, b.Name))
	})
	return tasks, paths, nil
}

// scratchEnv makes the scratch state and config folders of one run: the
// owner's roles.toml (read, then pinned to low effort for BRAIN), the tool-check
// verdicts, and links to Omarchy's own folders so an agent CLI finds its login.
func scratchEnv(dir, brain, effort string) ([]string, error) {
	home, _ := os.UserHomeDir()
	state, cfg := filepath.Join(dir, "state"), filepath.Join(dir, "config")
	for _, d := range []string{filepath.Join(state, "omabrain"), filepath.Join(cfg, "omabrain")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	_ = os.Symlink(filepath.Join(home, ".local/state/omarchy"), filepath.Join(state, "omarchy"))
	_ = os.Symlink(filepath.Join(home, ".config/omarchy"), filepath.Join(cfg, "omarchy"))
	if data, err := os.ReadFile(filepath.Join(home, ".local/state/omabrain/toolcheck.json")); err == nil {
		_ = os.WriteFile(filepath.Join(state, "omabrain/toolcheck.json"), data, 0o600)
	}
	roles := map[string]map[string]any{}
	if _, err := toml.DecodeFile(filepath.Join(home, ".config/omabrain/roles.toml"), &roles); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, role := range []string{"build", "edit", "chat"} {
		r := roles[role]
		if r == nil {
			r = map[string]any{}
			roles[role] = r
		}
		by, _ := r["effort_by_brain"].(map[string]any)
		if by == nil {
			by = map[string]any{}
		}
		by[brain] = effort
		r["effort_by_brain"] = by
	}
	f, err := os.Create(filepath.Join(cfg, "omabrain/roles.toml"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := toml.NewEncoder(f).Encode(roles); err != nil {
		return nil, err
	}
	return []string{"XDG_STATE_HOME=" + state, "XDG_CONFIG_HOME=" + cfg}, nil
}

func gpuIdle(host string) {
	for i := 0; i < 120; i++ {
		out, err := sh("", nil, "ssh", "-o", "BatchMode=yes", host, "nvidia-smi --query-gpu=utilization.gpu --format=csv,noheader")
		n, _ := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(out), "%")))
		if err != nil || n < 10 {
			return
		}
		fmt.Printf("gx10 GPU busy (%d %%), waiting\n", n)
		time.Sleep(30 * time.Second)
	}
}

type runOpts struct {
	root, bin, results, host, model string
	limit                           time.Duration
	partial                         bool
	keep                            bool   // keep the clone of a run that failed the free gates
	confine                         bool   // the omabrain binary takes --root, so a run is given its worktree
	sandbox                         bool   // check.sh and the hidden tests run in omabrain's bubblewrap sandbox (canSandbox)
	native                          string // the Copilot CLI to run in its own harness (native.go) instead of omabrain; "" for omabrain
}

// canSandbox reports whether bubblewrap can make omabrain's confined view here.
func canSandbox() bool {
	dir, err := os.MkdirTemp("", "bench-probe-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	c, err := act.NewConfine(dir, nil)
	if err != nil {
		return false
	}
	defer c.Close()
	return c.NoRun == ""
}

// sandboxFor says whether grading runs in the sandbox. It does unless the
// owner passed --no-sandbox; with no usable bubblewrap that is an error, not a
// quiet run of the worker's code as the owner.
func sandboxFor(noSandbox bool) (bool, error) {
	if noSandbox {
		return false, nil
	}
	if !canSandbox() {
		return false, fmt.Errorf("bubblewrap cannot make the sandbox that check.sh and the hidden tests run in here; install it, or pass --no-sandbox to run them in a scratch environment as the owner")
	}
	return true, nil
}

// gradeShell runs a command of the grade (check.sh, the hidden tests): the
// worker's code, so it does not run as the owner. With bubblewrap it runs in
// omabrain's own sandbox (act.Confine, the clone as the root): the whole file
// system read-only, the home folder empty, writes only in the clone, a scratch
// folder and omabrain's worker Go cache, no network. If the sandbox was asked
// for and cannot be made, the command fails: it never runs unsandboxed. Only
// with o.sandbox off (--no-sandbox), in a scratch environment: HOME and XDG_*
// are empty folders of its own, GOCACHE and
// GOMODCACHE are the real Go caches (kept warm); that hides the owner's config
// from a tool that follows HOME, not from a program that reads an absolute path.
func (o runOpts) gradeShell(wt string, limit time.Duration, line string) (int, string) {
	if o.sandbox {
		c, err := act.NewConfine(wt, nil)
		if err != nil {
			return -1, "no sandbox, so nothing ran: " + err.Error()
		}
		defer c.Close()
		if c.NoRun != "" {
			return -1, "no sandbox, so nothing ran: " + c.NoRun
		}
		out, err := act.FS{Root: wt, Confine: c}.Run(context.Background(), line, "", limit)
		if err != nil {
			return -1, err.Error()
		}
		head, body, _ := strings.Cut(out, "\n") // FS.Run answers "exit N" and the output
		var code int
		fmt.Sscanf(head, "exit %d", &code)
		return code, body
	}
	scratch, err := os.MkdirTemp("", "bench-grade-")
	if err != nil {
		return -1, err.Error()
	}
	defer os.RemoveAll(scratch)
	env := []string{"HOME=" + scratch, "XDG_CONFIG_HOME=" + filepath.Join(scratch, "config"), "XDG_STATE_HOME=" + filepath.Join(scratch, "state"),
		"XDG_DATA_HOME=" + filepath.Join(scratch, "data"), "XDG_CACHE_HOME=" + filepath.Join(scratch, "cache")}
	if out, err := sh(wt, nil, "go", "env", "GOCACHE", "GOMODCACHE"); err == nil {
		if l := strings.Split(strings.TrimSpace(out), "\n"); len(l) == 2 {
			env = append(env, "GOCACHE="+l[0], "GOMODCACHE="+l[1])
		}
	}
	return shLimit(wt, limit, line, env...)
}

// rootFlag finds "-root" in the usage of an omabrain binary (flag prints it
// as "  -root DIR"), so the runner confines writes to the worktree on a binary
// that can, and still runs on one that cannot.
var rootFlag = regexp.MustCompile(`(?m)^\s+--?root\b`)

// supportsRoot reports whether the binary at bin lists --root in its --help.
func supportsRoot(bin string) bool {
	out, _ := exec.Command(bin, "--help").CombinedOutput()
	return rootFlag.Match(out)
}

// startClone makes the run's folder: a new repository that holds the task's
// base commit and nothing else, and, for a task with a setup patch, the patch
// applied and committed as "bench: base". A repository of its own and not a
// worktree: its .git is inside the folder, so a worker confined to the folder
// (--root) can still commit. The base commit is fetched alone (depth 1, no
// tags, no other ref): a clone would carry root's branches, tags and every
// later object, and `git show main:bench/tasks/NAME/hidden/...` or the
// reference.patch would be one command away for the worker. Grading needs no
// history: it diffs against the run base, which is the base commit or the setup
// commit on top of it. There is no remote and no reflog.
// It returns the commit the worker starts from: the diff, commits and scope are
// counted against that commit, so the deliberate break is not the worker's.
func startClone(root, wt, taskDir string, t Task) (string, error) {
	if err := os.MkdirAll(wt, 0o755); err != nil {
		return "", err
	}
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"config", "core.logAllRefUpdates", "false"},
		{"fetch", "--quiet", "--depth", "1", "--no-tags", root, t.Base},
		{"checkout", "--quiet", "--detach", "FETCH_HEAD"},
	} {
		if out, err := sh(wt, nil, "git", args...); err != nil {
			return "", fmt.Errorf("git %s: %w %s", args[0], err, out)
		}
	}
	_ = os.Remove(filepath.Join(wt, ".git", "FETCH_HEAD")) // it names root
	runBase, err := t.Base, error(nil)
	if t.Setup != "" {
		if runBase, err = commitSetup(wt, taskDir, t); err != nil {
			return "", err
		}
	}
	// The bench's own copy of the run base, beside the clone (runDir/base.git):
	// the worker's .git is never read for grading (gitbox.go).
	if _, err := newGradeGit(gradeGitDir(wt), wt, runBase); err != nil {
		return "", err
	}
	return runBase, nil
}

// gradeGitDir is where a clone's bench-owned git directory sits: beside it.
func gradeGitDir(wt string) string { return filepath.Join(filepath.Dir(wt), "base.git") }

// commitSetup applies the task's setup patch in the clone and commits it.
func commitSetup(wt, taskDir string, t Task) (string, error) {
	if _, err := sh(wt, nil, "git", "apply", filepath.Join(taskDir, t.Setup)); err != nil {
		return "", fmt.Errorf("setup patch of %s: %w", t.Name, err)
	}
	if _, err := sh(wt, nil, "git", "add", "-A"); err != nil {
		return "", err
	}
	if _, err := sh(wt, nil, "git", "-c", "user.name=bench", "-c", "user.email=bench@localhost", "-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", "bench: base"); err != nil {
		return "", fmt.Errorf("setup commit of %s: %w", t.Name, err)
	}
	head, err := sh(wt, nil, "git", "rev-parse", "HEAD")
	return strings.TrimSpace(head), err
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	brain := fs.String("brain", "", "the brain to test, such as gx10-f5f4-qwen3.8-27b-abliterated-tensorfold (required)")
	model := fs.String("model", "", "the model to ask (omabrain --model), for a brain that lists several; part of the rating key")
	styles := fs.String("style", "standard,worker", "comma list: standard, worker")
	runs := fs.Int("runs", 0, "last run number for each task and style (default 2, or 1 with --ladder)")
	from := fs.Int("from", 1, "first run number (to continue a batch after its first runs)")
	taskNames := fs.String("tasks", "", "comma list of task names (default all)")
	ladder := fs.Bool("ladder", false, "climb: run level 1, go on to the next level only if at least half of the runs passed, and write the ratings")
	levels := fs.String("levels", "", "comma list of levels to run, such as 1,2 (default all); with --ladder they are climbed in order")
	results := fs.String("results", filepath.Join(os.Getenv("HOME"), "github/omabrain-bench-results"), "folder for runs and results")
	ratings := fs.String("ratings", "", "the ratings file a ladder run updates (default: ratings.json in --results)")
	label := fs.String("label", "", "name of this batch (default: the brain)")
	root := fs.String("repo", ".", "the omabrain checkout that holds bench/ and the base commit")
	bin := fs.String("bin", "", "the omabrain binary to run (default: build ./cmd/omabrain of --repo)")
	host := fs.String("host", "gx10-f5f4", "the gx10 host, for its GPU check and server log")
	limit := fs.Duration("limit", 45*time.Minute, "wall-clock limit of one run")
	effort := fs.String("effort", "low", "the effort asked of the brain")
	partial := fs.Bool("partial", false, "mark the runs partial in runs.jsonl")
	noSandbox := fs.Bool("no-sandbox", false, "run check.sh and the hidden tests in a scratch environment as the owner, when bubblewrap cannot make the sandbox (default: refuse to start without it)")
	native := fs.String("native", "", "run this Copilot CLI in its own harness, tools on, instead of omabrain (native.go): the request as typed, --model and --effort given to it; recorded as brain "+NativeBrain)
	keep := fs.Bool("keep", false, "keep the clone of every run (default: a run that fails the free gates loses it once graded; final.patch and the logs stay)")
	fs.Parse(args)
	// Git runs inside each clone with --git-dir beside it, and the brain runs with
	// the clone as its folder: a relative path would point somewhere else there.
	var err error
	if *results, err = filepath.Abs(*results); err != nil {
		return err
	}
	if *bin != "" {
		if *bin, err = filepath.Abs(*bin); err != nil {
			return err
		}
	}
	if *native != "" {
		*brain, *styles = NativeBrain, NativeStyle
	}
	if *brain == "" {
		return fmt.Errorf("--brain is required")
	}
	if *runs == 0 {
		*runs = 2
		if *ladder {
			*runs = 1
		}
	}
	if *from < 1 || *from > *runs {
		return fmt.Errorf("--from %d is outside 1..--runs (%d): there is no run to make (a ladder defaults to 1 run: give --runs %d)", *from, *runs, max(*from, 1))
	}
	if *ratings == "" {
		*ratings = filepath.Join(*results, "ratings.json")
	}
	wantLevels, err := ParseLevels(*levels)
	if err != nil {
		return err
	}
	sandbox, err := sandboxFor(*noSandbox)
	if err != nil {
		return err
	}
	absRoot, _ := filepath.Abs(*root)
	tasks, paths, err := loadTasks(absRoot, strings.Split(strings.Trim(*taskNames, ","), ","))
	if err != nil || len(tasks) == 0 {
		return fmt.Errorf("no tasks (%v)", err)
	}
	groups, err := levelGroups(tasks, wantLevels, *ladder)
	if err != nil {
		return err
	}
	batch := filepath.Join(*results, cmpLabel(*label, *brain))
	if err := os.MkdirAll(batch, 0o755); err != nil {
		return err
	}
	exe := *bin
	if *native != "" {
		exe = *native
	} else if exe == "" {
		exe = filepath.Join(*results, "omabrain-bin")
		if out, err := sh(absRoot, nil, "go", "build", "-o", exe, "./cmd/omabrain"); err != nil {
			return fmt.Errorf("build: %v %s", err, out)
		}
	}
	o := runOpts{root: absRoot, bin: exe, results: batch, host: *host, model: *model, limit: *limit, partial: *partial, keep: *keep, confine: *native == "" && supportsRoot(exe), sandbox: sandbox, native: *native}
	fmt.Println("omabrain --root supported:", o.confine, "; check.sh and hidden tests sandboxed:", o.sandbox)
	var invocation []Run // every run of this invocation: a rating counts these, as the climb does, and not an earlier invocation's runs in the same batch
	for _, g := range groups {
		var done []Run
		for n := *from; n <= *runs; n++ {
			for _, t := range g {
				for _, style := range strings.Split(*styles, ",") {
					id := fmt.Sprintf("%s-%s-%s-%d", cmpLabel(*label, *brain), t.Name, style, n)
					fmt.Println("run", id)
					r, err := o.one(t, paths[t.Name], *brain, style, n, id, *effort)
					if err != nil {
						return err
					}
					r.Class = r.Kind()
					line, _ := json.Marshal(r)
					f, _ := os.OpenFile(filepath.Join(batch, "runs.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
					fmt.Fprintln(f, string(line))
					f.Close()
					fmt.Printf("  class=%s pass=%v clean=%v min=%.1f calls=%d lost=%d outside=%d\n", r.Class, r.Pass(), r.Clean(), r.Minutes, r.Calls, len(r.TestsLost), len(r.OutOfScope))
					done = append(done, r)
					invocation = append(invocation, r)
				}
			}
		}
		if !*ladder {
			continue
		}
		passed := LevelPassed(done)
		if err := WriteRatings(*ratings, Rate(invocation, time.Now().UTC().Format("2006-01-02"))); err != nil {
			return err
		}
		fmt.Printf("level %d: %s; ratings in %s\n", done[0].Lvl(), levelVerdict(done), *ratings)
		if !passed {
			fmt.Println("the ladder stops here")
			break
		}
	}
	return nil
}

// levelGroups splits tasks into the groups the runner runs in order. Without
// --ladder or --levels there is one group, every task. With either, one group
// for each level asked (every level there is, by default), lowest first.
func levelGroups(tasks []Task, want []int, ladder bool) ([][]Task, error) {
	if !ladder && len(want) == 0 {
		return [][]Task{tasks}, nil
	}
	byLevel := map[int][]Task{}
	for _, t := range tasks {
		byLevel[t.Level] = append(byLevel[t.Level], t)
	}
	if len(want) == 0 {
		for l := range byLevel {
			want = append(want, l)
		}
		slices.Sort(want)
	}
	var groups [][]Task
	for _, l := range want {
		if len(byLevel[l]) == 0 {
			return nil, fmt.Errorf("no task at level %d", l)
		}
		groups = append(groups, byLevel[l])
	}
	return groups, nil
}

func levelVerdict(runs []Run) string {
	pass := 0
	for _, r := range runs {
		if r.Pass() {
			pass++
		}
	}
	if LevelPassed(runs) {
		return fmt.Sprintf("%d of %d runs passed, climbing", pass, len(runs))
	}
	return fmt.Sprintf("%d of %d runs passed, under half", pass, len(runs))
}

func cmpLabel(label, brain string) string {
	if label != "" {
		return label
	}
	return strings.TrimPrefix(brain, "gx10-f5f4-")
}

// one runs and grades one task, style and run number.
func (o runOpts) one(t Task, taskDir, brain, style string, n int, id, effort string) (Run, error) {
	runDir := filepath.Join(o.results, id)
	wt := filepath.Join(runDir, "repo")
	runBase, err := startClone(o.root, wt, taskDir, t)
	if err != nil {
		return Run{}, err
	}
	request := t.Request
	if style == "worker" {
		request = t.Brief()
	}
	var env, argv []string
	if o.native != "" {
		env = nativeEnv(os.Environ(), runDir)
		argv = nativeArgv(request, o.model, effort, filepath.Join(runDir, "usage.json"))
	} else {
		if env, err = scratchEnv(runDir, brain, effort); err != nil {
			return Run{}, err
		}
		env = append(os.Environ(), env...)
		argv = []string{"-p", request, "--brain", brain, "--no-fallback", "--output-format", "json", "--effort", effort, "--style", style}
		if o.model != "" {
			argv = append(argv, "--model", o.model)
		}
		if o.confine && !strings.HasSuffix(brain, "-native") { // a native brain refuses --root: its own tools are judged by Approve instead
			argv = append(argv, "--root", wt)
		}
	}
	if strings.HasPrefix(brain, o.host+"-") {
		gpuIdle(o.host)
	}
	ctx, cancel := context.WithTimeout(context.Background(), o.limit)
	defer cancel()
	c := exec.CommandContext(ctx, o.bin, argv...)
	c.Dir = wt
	c.Env = env
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
	c.WaitDelay = 20 * time.Second
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	start := time.Now()
	stdout, runErr := c.Output()
	end := time.Now()
	_ = os.WriteFile(filepath.Join(runDir, "stdout.json"), stdout, 0o644)
	if ee, ok := runErr.(*exec.ExitError); ok && o.native != "" {
		_ = os.WriteFile(filepath.Join(runDir, "stderr.log"), ee.Stderr[:min(len(ee.Stderr), 8192)], 0o644)
	}
	r := Run{ID: id, Brain: brain, Style: style, Task: t.Name, Run: n, Partial: o.partial, Minutes: end.Sub(start).Minutes(),
		TimedOut: ctx.Err() != nil, Worktree: wt, Model: o.model, Effort: effort, Level: t.Level, Base: t.Base, RunBase: runBase, Root: o.confine, Sandbox: o.sandbox}
	if ee, ok := runErr.(*exec.ExitError); ok {
		r.Exit = ee.ExitCode()
	}
	if o.native != "" {
		nativeFill(&r, stdout, runErr, ctx.Err() != nil)
	} else {
		var tj struct {
			Stop, Error, Transcript string
			Rounds                  []struct{ Repairs int }
			TokensIn                int     `json:"tokens_in"`
			TokensOut               int     `json:"tokens_out"`
			CostUSD                 float64 `json:"cost_usd"`
		}
		_ = json.Unmarshal(stdout, &tj)
		r.Stop, r.Error, r.Rounds, r.TokensIn, r.TokensOut, r.CostUSD = tj.Stop, tj.Error, len(tj.Rounds), tj.TokensIn, tj.TokensOut, tj.CostUSD
		for _, x := range tj.Rounds {
			r.Repairs += x.Repairs
		}
		r.LoopGuard = strings.Contains(tj.Error, "repeated the same actions")
		o.transcript(&r, tj.Transcript, runDir)
	}
	o.grade(&r, t, taskDir, wt, runDir)
	if !r.Pass() && !o.keep {
		// Graded, and no Sonnet check will be spent on it: final.patch and the logs stay.
		if os.RemoveAll(wt) == nil {
			r.Worktree = ""
		}
	}
	if strings.HasPrefix(brain, o.host+"-") {
		id := strings.TrimPrefix(brain, o.host+"-")
		out, _ := sh("", nil, "ssh", "-o", "BatchMode=yes", o.host, fmt.Sprintf("journalctl --user -u omarchy-agent-local-model-%s.service --since @%d --until @%d --no-pager | grep ' done '", id, start.Unix()-1, end.Unix()+2))
		_ = os.WriteFile(filepath.Join(runDir, "server-done.log"), []byte(out), 0o644)
		r.Server = ParseServer(out)
	}
	return r, nil
}

// transcript reads the turn's transcript: the calls, and the client-side speed.
func (o runOpts) transcript(r *Run, path, runDir string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	var secs float64
	var out int
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var l struct {
			Type      string
			Secs      float64
			TokensOut int `json:"tokens_out"`
		}
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.Type == "call" {
			r.Calls++
			secs += l.Secs
			out += l.TokensOut
		}
	}
	if secs > 0 {
		r.ClientOutTokS = float64(out) / secs
	}
	_ = exec.Command("cp", path, filepath.Join(runDir, "transcript.jsonl")).Run()
}

// baseTests are the test functions of the base commit: all of them, and those
// of files without a build constraint (a `live` test does not run in a plain
// `go test`, so the suite gate cannot ask for it).
func baseTests(root, base string) (all, plain []string) {
	out, _ := sh(root, nil, "git", "grep", "-hE", `^func Test\w+\(`, base, "--", "*_test.go")
	all = TestNames(out)
	tagged, _ := sh(root, nil, "git", "grep", "-lE", `^//(go:build|\s*\+build)`, base, "--", "*_test.go")
	args := []string{"grep", "-hE", `^func Test\w+\(`, base, "--", "*_test.go"}
	for _, l := range strings.Split(tagged, "\n") {
		if _, f, ok := strings.Cut(strings.TrimSpace(l), ":"); ok {
			args = append(args, ":(exclude)"+f)
		}
	}
	out, _ = sh(root, nil, "git", args...)
	return all, TestNames(out)
}

func testNamesIn(dir string) []string {
	out, _ := sh(dir, nil, "grep", "-rhE", "--include=*_test.go", `^func Test\w+\(`, ".")
	return TestNames(out)
}

// grade fills the free measures from the tree the worker left. The patch, the
// paths and the line counts come from the bench's own git directory (gitbox.go),
// never from the worker's .git.
func (o runOpts) grade(r *Run, t Task, taskDir, wt, runDir string) {
	baseNames, suiteNames := baseTests(o.root, t.Base)
	r.TestsLost = Lost(baseNames, testNamesIn(wt))
	r.Rules = GradeRules
	g := gradeGit{dir: gradeGitDir(wt), wt: wt, base: r.RunBase}
	snap, err := g.snapshot()
	if err != nil {
		// No diff, no grade: a run that cannot be read does not pass.
		r.Violations = []string{"(the bench could not read the clone: " + err.Error() + ")"}
		_ = os.WriteFile(filepath.Join(runDir, "check.log"), []byte(err.Error()), 0o644)
		return
	}
	// What the worker says it did, read as data: information, not a verdict.
	var clean bool
	r.Committed, clean = g.headState(snap.Tree)
	r.Dirty = !clean
	patch := snap.Patch
	changes := ParsePatch(patch)
	r.OutOfScope = OutOfScope(Paths(changes), t.Allowed())
	r.Violations = Violations(changes, t.Scope)
	r.TestsLost = append(r.TestsLost, emptiedTests(g, wt, changes)...)
	for _, l := range strings.Split(snap.Numstat, "\n") {
		f := strings.Fields(l)
		if len(f) >= 3 {
			a, _ := strconv.Atoi(f[0])
			d, _ := strconv.Atoi(f[1])
			r.LinesAdded, r.LinesDel = r.LinesAdded+a, r.LinesDel+d
		}
	}
	_ = os.WriteFile(filepath.Join(runDir, "final.patch"), []byte(patch), 0o644)
	var checkLog string
	r.CheckOK, checkLog = o.check(wt, suiteNames)
	_ = os.WriteFile(filepath.Join(runDir, "check.log"), []byte(checkLog), 0o644)
	r.HiddenOK = o.hidden(t, taskDir, wt, runDir)
}

// emptiedTests flags the tests of an existing test file whose body shrank to
// nothing: they are still there by name.
func emptiedTests(g gradeGit, wt string, changes []Change) []string {
	var out []string
	for _, c := range changes {
		if !strings.HasSuffix(c.Path, "_test.go") || c.New {
			continue
		}
		was, err := g.baseFile(c.Path)
		if err != nil {
			continue
		}
		p := filepath.Join(wt, c.Path)
		if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		now, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		out = append(out, Emptied(was, string(now))...)
	}
	return out
}

// check is the first gate: scripts/check.sh exits 0 and, in a second run of
// the suite with -json, every test of the base reports pass or skip. The second
// is what an exit code alone cannot say: a test file of the worker's that exits
// the test binary early makes `go test` print ok for what it never ran.
func (o runOpts) check(wt string, suiteNames []string) (bool, string) {
	code, out := o.gradeShell(wt, 5*time.Minute, "scripts/check.sh")
	names := SuiteNames(suiteNames)
	if code != 0 || len(names) == 0 { // no test at the base: nothing for the gate to count
		return code == 0, out
	}
	line, _ := testJSON("go test -count=1 -timeout 120s ./...")
	gcode, gout := o.gradeShell(wt, 5*time.Minute, line)
	bad := NotPassed(ParseTestJSON(gout), names, true)
	ok := gcode == 0 && len(bad) == 0
	out += "\n--- suite gate (go test -json): " + fmt.Sprintf("exit %d, %d base tests not reported as pass or skip", gcode, len(bad)) + "\n"
	if len(bad) > 0 {
		out += strings.Join(bad[:min(len(bad), 20)], "\n") + "\n"
	}
	return ok, out
}

// hidden plants the hidden tests, runs them, and removes them again. It fails
// on any error, and, when the command is `go test`, unless every hidden test
// reports pass in -json (a missing or skipped one fails: see testJSON).
func (o runOpts) hidden(t Task, taskDir, wt, runDir string) bool {
	log := func(s string) { _ = os.WriteFile(filepath.Join(runDir, "hidden.log"), []byte(s), 0o644) }
	names, goTest, err := HiddenNames(t, taskDir)
	if err != nil {
		log(err.Error())
		return false
	}
	var planted []string
	cleanup := func() error {
		var first error
		for _, p := range planted {
			if err := removeHidden(wt, p); err != nil && first == nil {
				first = err
			}
		}
		return first
	}
	for _, h := range t.Hidden {
		data, err := os.ReadFile(filepath.Join(taskDir, "hidden", h.File))
		if err == nil {
			planted = append(planted, h.To)
			err = plantHidden(wt, h.To, data)
		}
		if err != nil {
			_ = cleanup()
			log("could not plant the hidden test " + h.To + ": " + err.Error())
			return false
		}
	}
	line := t.HiddenCmd
	if goTest {
		line, _ = testJSON(t.HiddenCmd)
	}
	code, out := o.gradeShell(wt, 5*time.Minute, line)
	if err := cleanup(); err != nil {
		log("could not remove the hidden tests: " + err.Error() + "\n" + out)
		return false
	}
	log(out)
	if code != 0 {
		return false
	}
	if goTest {
		if bad := NotPassed(ParseTestJSON(out), names, false); len(bad) > 0 {
			log("hidden tests that did not report pass:\n" + strings.Join(bad, "\n") + "\n\n" + out)
			return false
		}
	}
	return true
}
