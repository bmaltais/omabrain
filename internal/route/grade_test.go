package route

import (
	"testing"

	"github.com/bmaltais/omabrain/internal/outcome"
)

func TestGrade(t *testing.T) {
	cmd := func(line string, exit int) Command { return Command{Line: line, Exit: exit} }
	tests := []struct {
		name string
		task Task
		ev   Evidence
		want Result
	}{
		{"build: tests ran and passed", TaskBuild, Evidence{Commands: []Command{cmd("go test ./...", 0)}, Answered: true}, outcome.OK},
		{"build: tests failed", TaskBuild, Evidence{Commands: []Command{cmd("go test ./...", 1)}, Answered: true}, outcome.Fail},
		{"build: nothing ran, only said so", TaskBuild, Evidence{Answered: true}, outcome.Fail},
		{"build: only a non-build command ran", TaskBuild, Evidence{Commands: []Command{cmd("ls", 0), cmd("cat go.mod", 0)}, Answered: true}, outcome.Fail},
		{"build: failed, then fixed and green", TaskBuild, Evidence{Commands: []Command{cmd("go build ./...", 2), cmd("go build ./...", 0)}}, outcome.OK},
		{"build: green, then an edit broke it", TaskBuild, Evidence{Commands: []Command{cmd("go build ./...", 0), cmd("go test ./...", 1)}}, outcome.Fail},
		{"build: a later plain command does not hide the build", TaskBuild, Evidence{Commands: []Command{cmd("go build ./...", 0), cmd("ls", 1)}}, outcome.OK},
		{"build: inside a pipeline", TaskBuild, Evidence{Commands: []Command{cmd("cd x && go test ./... | tail", 0)}}, outcome.OK},
		{"edit: a file changed", TaskEdit, Evidence{FilesChanged: 1, Answered: true}, outcome.OK},
		{"edit: three files changed, no answer text", TaskEdit, Evidence{FilesChanged: 3}, outcome.OK},
		{"edit: only said something", TaskEdit, Evidence{Answered: true}, outcome.Fail},
		{"edit: nothing", TaskEdit, Evidence{}, outcome.Fail},
		{"chat: answered", TaskChat, Evidence{Answered: true}, outcome.OK},
		{"chat: no answer", TaskChat, Evidence{}, outcome.Fail},
		{"chat: a file changed but no answer", TaskChat, Evidence{FilesChanged: 1}, outcome.Fail},
		{"unknown type is graded as chat", Task("weird"), Evidence{Answered: true}, outcome.OK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Grade(tc.task, tc.ev); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestIsBuildCommand(t *testing.T) {
	yes := []string{"go test ./...", "go build -o x ./cmd/x", "go vet ./...", "make", "make test", "npm test", "npm run build", "pnpm test",
		"cargo test --release", "pytest -q", "python3 -m pytest", "scripts/check.sh", "./scripts/check.sh", "cd a && make -j4", "tsc --noEmit", "cmake --build out"}
	no := []string{"ls", "cat Makefile", "git commit -m 'go test'", "echo hello", "grep -r test .", "go run .", "gofmt -l .", "test -f x", "cd testdata"}
	for _, l := range yes {
		if !IsBuildCommand(l) {
			t.Errorf("%q should be a build command", l)
		}
	}
	for _, l := range no {
		if IsBuildCommand(l) {
			t.Errorf("%q should not be a build command", l)
		}
	}
}
