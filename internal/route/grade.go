package route

import (
	"regexp"

	"github.com/bmaltais/omabrain/internal/outcome"
)

// Result is what Grade returns: outcome.OK or outcome.Fail.
type Result = outcome.Result

// Command is one command a turn ran.
type Command struct {
	Line string // the command line, as run
	Exit int    // its exit code
}

// Evidence is what the caller saw of a finished turn. The caller fills it from
// the turn's actions; Grade reads no files and runs nothing.
type Evidence struct {
	Commands     []Command
	FilesChanged int  // how many files the turn's actions changed
	Answered     bool // the brain answered (it said something or acted)
}

// Grade scores a turn by what its task type asks for (docs/routing.md, "The
// quality signal"):
//
//   - build passes when the last build or test command the turn ran exited 0.
//     The last one counts, so a fix that ends green passes and an edit that
//     breaks a green build does not.
//   - edit passes when the turn changed at least one file.
//   - chat passes when the brain answered.
//
// A turn that only said something when its type asks for a change fails. The
// later "corrected" line is the caller's, when the person corrects the answer.
func Grade(task Task, ev Evidence) Result {
	pass := false
	switch task {
	case TaskBuild:
		for i := len(ev.Commands) - 1; i >= 0; i-- {
			if IsBuildCommand(ev.Commands[i].Line) {
				pass = ev.Commands[i].Exit == 0
				break
			}
		}
	case TaskEdit:
		pass = ev.FilesChanged > 0
	default: // chat, and a task type this version does not know
		pass = ev.Answered
	}
	if pass {
		return outcome.OK
	}
	return outcome.Fail
}

// buildCmd matches a command line that builds, tests, vets, or checks. It looks
// for the tool anywhere in the line, so `cd x && go test ./...` counts.
var buildCmd = regexp.MustCompile(`(?:^|[\s;&|(])(?:` +
	`go (?:build|test|vet|install)|make|cmake|ninja|meson|` +
	`(?:npm|pnpm|yarn|bun)(?: run)? (?:test|build|check|lint|typecheck)|` +
	`cargo (?:build|test|check|clippy)|` +
	`pytest|python3? -m (?:pytest|unittest)|tox|` +
	`tsc|eslint|ruff|mypy|golangci-lint|shellcheck|` +
	`mvn|gradle|gradlew|dotnet (?:build|test)|` +
	`(?:\./)?scripts/check\.sh` +
	`)(?:\s|$)`)

// IsBuildCommand reports whether a command line builds or tests something. The
// list is short and by name; add a tool when a turn that used it was misgraded.
func IsBuildCommand(line string) bool {
	return buildCmd.MatchString(line)
}
