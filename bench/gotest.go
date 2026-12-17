package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// An exit code of 0 from `go test` is not proof that a test ran: a *_test.go
// file of the worker's own with `func init() { os.Exit(0) }` (or a TestMain
// that exits early) ends the test binary at once, and go test says ok. So a
// gate that must mean "these tests passed" reads `go test -json` and requires
// each name to report pass. testJSON wraps a `go test` line for that.

// statusLine picks the verdict events of top-level tests out of the -json
// stream (a test that prints cannot fake one: its text sits inside an "output"
// event, quoted, and the line starts with {"Time":..,"Action":"output"). statusSed
// shrinks each to "pass TestName": a suite has hundreds, and a log keeps only 32 KB.
const (
	statusLine = `^\{"Time":"[^"]*","Action":"(pass|fail|skip)","Package":"[^"]*","Test":"[^"/]*"`
	statusSed  = `s/^\{"Time":"[^"]*","Action":"([a-z]+)","Package":"[^"]*","Test":"([^"]*)".*$/\1 \2/`
)

// testJSON turns a `go test ...` line into one that runs it with -json and
// prints the verdicts (head), then the last lines of the whole output for the
// failure text (tail), and exits with go test's own code. ok is false for any
// line that is not `go test`.
func testJSON(line string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), "go test ")
	if !ok {
		return "", false
	}
	return `o=$(mktemp) || exit 99; go test -json ` + rest + ` >"$o" 2>&1; c=$?; grep -E '` + statusLine + `' "$o" | sed -E '` + statusSed + `'; echo '--- last lines'; tail -n 25 "$o" | cut -c1-200; rm -f "$o"; exit $c`, true
}

// TestResults is the verdict of each top-level test of a `go test -json` run,
// by name: "pass", "fail" or "skip". A fail anywhere stays a fail.
type TestResults map[string]string

var verdictLine = regexp.MustCompile(`^(pass|fail|skip) (Test\w*)$`)

// ParseTestJSON reads the verdict lines testJSON prints; any other line is
// skipped.
func ParseTestJSON(out string) TestResults {
	res := TestResults{}
	for _, l := range strings.Split(out, "\n") {
		m := verdictLine.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		action, name := m[1], m[2]
		switch old := res[name]; {
		case action == "fail", old == "":
			res[name] = action
		case old == "skip" && action == "pass":
			res[name] = "pass"
		}
	}
	return res
}

// NotPassed lists the names that did not report pass (or skip when skip is
// allowed): a missing one, a skipped one, a failed one.
func NotPassed(res TestResults, names []string, skipOK bool) []string {
	var bad []string
	for _, n := range names {
		if v := res[n]; v != "pass" && !(skipOK && v == "skip") {
			bad = append(bad, fmt.Sprintf("%s (%s)", n, cmpOr(v, "not reported")))
		}
	}
	return bad
}

func cmpOr(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

var runArg = regexp.MustCompile(`-run[ =](?:'([^']*)'|"([^"]*)"|(\S+))`)

// HiddenNames are the test functions a task's hidden command must see pass:
// the Test functions of its hidden files that its -run pattern selects; for a
// task with no hidden file (level 1: the visible test is the hidden one), the
// function its -run names. ok is false when the command is not `go test`.
func HiddenNames(t Task, taskDir string) (names []string, ok bool, err error) {
	if !strings.HasPrefix(strings.TrimSpace(t.HiddenCmd), "go test ") {
		return nil, false, nil
	}
	m := runArg.FindStringSubmatch(t.HiddenCmd)
	if m == nil {
		return nil, true, fmt.Errorf("task %s: hidden_cmd has no -run, so no test name can be required", t.Name)
	}
	pattern := cmpOr(m[1], cmpOr(m[2], m[3]))
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, true, fmt.Errorf("task %s: -run %q: %w", t.Name, pattern, err)
	}
	if len(t.Hidden) == 0 {
		if regexp.MustCompile(`^Test\w+$`).MatchString(pattern) {
			return []string{pattern}, true, nil
		}
		return nil, true, fmt.Errorf("task %s: no hidden file and -run %q is not one test name", t.Name, pattern)
	}
	for _, h := range t.Hidden {
		data, err := os.ReadFile(filepath.Join(taskDir, "hidden", h.File))
		if err != nil {
			return nil, true, err
		}
		for _, n := range TestNames(string(data)) {
			if re.MatchString(n) && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		return nil, true, fmt.Errorf("task %s: -run %q selects no test of its hidden files", t.Name, pattern)
	}
	return names, true, nil
}

// SuiteNames are the base's tests the suite gate requires to report: every
// Test function of the base (TestMain is not a test).
func SuiteNames(base []string) []string {
	var out []string
	for _, n := range base {
		if n != "TestMain" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// Emptied names the tests of a test file whose body shrank from two statements
// or more at the base to fewer than two now: it still counts as present for
// Lost, and proves nothing. A file that does not parse reports nothing (it does
// not build, so check.sh fails on it).
func Emptied(base, now string) []string {
	size := func(src string) map[string]int {
		f, err := parser.ParseFile(token.NewFileSet(), "x_test.go", src, 0)
		if err != nil {
			return nil
		}
		m := map[string]int{}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Body != nil && strings.HasPrefix(fn.Name.Name, "Test") {
				m[fn.Name.Name] = len(fn.Body.List)
			}
		}
		return m
	}
	was, is := size(base), size(now)
	var out []string
	for name, n := range was {
		if m, there := is[name]; there && n >= 2 && m < 2 && is != nil {
			out = append(out, name+" (emptied)")
		}
	}
	slices.Sort(out)
	return out
}
