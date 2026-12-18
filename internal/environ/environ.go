// Package environ says, in a few lines, what the machine is that a turn runs
// on: the OS, the shell, the date, the git state of the working folder, and the
// names of a few variables that are set. The brain reads it in the first
// message of a turn, so it need not guess or probe the machine. Gather reads
// only what its Source gives it, so a test injects the values; Here is the
// Source of the real machine.
package environ

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/bmaltais/omabrain/internal/gitfact"
)

// Vars are the variables the block names when they are set. Their values never
// appear in it.
var Vars = []string{"HERDR_ENV", "TMUX", "SSH_CONNECTION", "CI"}

// Source is what the caller reads from the machine. Getenv reads a variable,
// ReadFile reads /etc/os-release, GOOS is the platform's name, Now is the time
// of the turn in the local zone, and Git says the branch of the working folder's
// repository and how many of its files are changed (ok is false outside one).
// A nil func or a zero field leaves its line out.
type Source struct {
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)
	GOOS     string
	Now      time.Time
	Git      func() (branch string, files int, ok bool)
}

// Facts is what the block says. An empty field is left out.
type Facts struct {
	OS    string
	Shell string
	Date  string
	Git   string
	Set   []string
}

// Here is the Source of the real machine for the working folder dir: the
// process's environment, /etc/os-release, the clock, and the git state of dir.
func Here(ctx context.Context, dir string) Source {
	return Source{
		Getenv:   os.Getenv,
		ReadFile: os.ReadFile,
		GOOS:     runtime.GOOS,
		Now:      time.Now(),
		Git:      func() (string, int, bool) { return gitfact.Describe(ctx, dir) },
	}
}

// Gather reads src into the facts of the block. It never fails: a piece it
// cannot read is left empty.
func Gather(src Source) Facts {
	var f Facts
	f.OS = osName(src)
	if src.Getenv != nil {
		if sh := src.Getenv("SHELL"); sh != "" {
			f.Shell = filepath.Base(sh)
		}
		for _, name := range Vars {
			if src.Getenv(name) != "" {
				f.Set = append(f.Set, name)
			}
		}
	}
	if !src.Now.IsZero() {
		f.Date = src.Now.Format("2006-01-02")
	}
	if src.Git != nil {
		if branch, files, ok := src.Git(); ok {
			f.Git = gitText(branch, files)
		}
	}
	return f
}

// osName is PRETTY_NAME from os-release, else the platform's name.
func osName(src Source) string {
	if src.ReadFile != nil {
		if data, err := src.ReadFile("/etc/os-release"); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
					if name := strings.Trim(strings.TrimSpace(v), `"`); name != "" {
						return name
					}
				}
			}
		}
	}
	return src.GOOS
}

func gitText(branch string, files int) string {
	switch files {
	case 0:
		return branch + ", clean"
	case 1:
		return branch + ", 1 file changed"
	}
	return fmt.Sprintf("%s, %d files changed", branch, files)
}

// Block is the section the first message of a turn carries, "" when there is
// nothing to say.
func (f Facts) Block() string {
	var lines []string
	add := func(name, value string) {
		if value != "" {
			lines = append(lines, "- "+name+": "+value)
		}
	}
	add("OS", f.OS)
	add("Shell", f.Shell)
	add("Date", f.Date)
	add("Git", f.Git)
	if len(f.Set) > 0 {
		add("Set", strings.Join(f.Set, ", "))
	}
	if len(lines) == 0 {
		return ""
	}
	return "# Environment\n" + strings.Join(lines, "\n")
}
