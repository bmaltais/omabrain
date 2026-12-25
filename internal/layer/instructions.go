package layer

import (
	"fmt"
	"path/filepath"
	"strings"
)

// MaxImportDepth is how many levels of "@path" imports are followed. A file
// imported at a deeper level is skipped with a warning (Claude Code's limit is
// also five hops).
const MaxImportDepth = 5

// Origin says why a file was read.
type Origin int

const (
	Global  Origin = iota // ~/.agents/AGENTS.md or ~/.claude/CLAUDE.md
	Project               // an AGENTS.md, CLAUDE.md or CLAUDE.local.md from the repository root down to the working folder
	Import                // a file named by an "@path" line
	Vault                 // the _CLAUDE.md of the vault OBSIDIAN_VAULT_PATH names
)

func (o Origin) String() string {
	return [...]string{"global", "project", "import", "vault"}[o]
}

// File is one file that was read.
type File struct {
	Path       string // absolute, as found (symlinks not resolved)
	Origin     Origin
	ImportedBy string // the importing file, for an Import
}

// Instructions is what the instruction files say, ready for the system prompt.
type Instructions struct {
	// Text is the system-prompt block: a short preamble, then each file in an
	// <instructions file="..."> tag, from the most general to the nearest to
	// the working folder. It is empty when no file has any text.
	Text string
	// Files lists every file read, in reading order, even one with no text.
	Files []File
	// Warnings are problems that did not stop the work: an import that is
	// missing, loops, or goes too deep, or a file that cannot be read.
	Warnings []string
}

const instructionsPreamble = "These instruction files are listed from the most general to the nearest to the working folder. When two disagree, the later file wins. What the person types in a turn overrides all of them."

// VaultVar names the environment variable that points at an Obsidian vault
// (Claude Code's OBSIDIAN_VAULT_PATH convention, which the owner sets in
// ~/.claude/settings.json). When it is set, the vault's _CLAUDE.md is read
// first, before the global files: the vault's operating manual is the most
// general instruction there is, and it governs every note an agent writes.
const VaultVar = "OBSIDIAN_VAULT_PATH"

// vaultManual is the file read from the vault the variable names.
const vaultManual = "_CLAUDE.md"

// LoadInstructions reads the AGENTS.md instructions that apply to workdir, per
// docs/standards.md:
//
//   - when OBSIDIAN_VAULT_PATH is set and holds a _CLAUDE.md, that manual;
//   - the global files ~/.agents/AGENTS.md, then ~/.claude/CLAUDE.md;
//   - then, for every folder from the repository root down to workdir, its
//     AGENTS.md, or its CLAUDE.md when it has no AGENTS.md, then its
//     CLAUDE.local.md (Claude Code's private file for the project).
//
// A file that resolves to one already read (a link) is read once. The nearest
// file comes last. A line that is only "@path" is replaced by the text of that
// file (see expand). The error is for a workdir that is not an absolute path to
// a folder; every other problem is a warning.
func LoadInstructions(env Env, workdir string) (Instructions, error) {
	dirs, err := env.chain(workdir)
	if err != nil {
		return Instructions{}, err
	}
	r := &reader{env: env, seen: map[string]bool{}}
	var cands []File
	if v := env.envGetenv(VaultVar); v != "" {
		if p := filepath.Join(v, vaultManual); env.isFile(p) {
			cands = append(cands, File{Path: p, Origin: Vault})
		} else {
			r.warn("%s: %s is not a file, vault manual not read", VaultVar, filepath.Join(v, vaultManual))
		}
	}
	if env.Home != "" {
		cands = append(cands,
			File{Path: filepath.Join(env.Home, ".agents", "AGENTS.md"), Origin: Global},
			File{Path: filepath.Join(env.Home, ".claude", "CLAUDE.md"), Origin: Global})
	}
	for _, d := range dirs {
		p := filepath.Join(d, "AGENTS.md")
		if !env.isFile(p) {
			p = filepath.Join(d, "CLAUDE.md")
		}
		cands = append(cands, File{Path: p, Origin: Project},
			File{Path: filepath.Join(d, "CLAUDE.local.md"), Origin: Project})
	}
	var parts []string
	for _, c := range cands {
		if !env.isFile(c.Path) {
			continue
		}
		body, ok := r.include(c, nil, 0, false)
		if ok && strings.TrimSpace(body) != "" {
			parts = append(parts, fmt.Sprintf("<instructions file=%q>\n%s\n</instructions>", c.Path, body))
		}
	}
	out := Instructions{Files: r.files, Warnings: r.warnings}
	if len(parts) > 0 {
		out.Text = instructionsPreamble + "\n\n" + strings.Join(parts, "\n\n")
	}
	return out, nil
}

// reader carries what one call to LoadInstructions has seen.
type reader struct {
	env      Env
	seen     map[string]bool // resolved paths already included
	files    []File
	warnings []string
}

func (r *reader) warn(format string, a ...any) {
	r.warnings = append(r.warnings, fmt.Sprintf(format, a...))
}

// include reads f and returns its text with its imports expanded. stack holds
// the resolved paths of the files being expanded, to find a loop. ok is false
// when the file was already included or could not be read. confined says that
// the file came from the work root's files (Env.Root): it, and so every file it
// imports, must resolve inside the root or the allowed paths, or it is skipped.
func (r *reader) include(f File, stack []string, depth int, confined bool) (string, bool) {
	real := r.env.real(f.Path)
	if r.seen[real] {
		return "", false
	}
	confined = confined || r.env.inRoot(f.Path)
	if confined && !r.env.readable(f.Path) {
		r.warn("%s: resolves outside the work root, skipped", f.Path)
		return "", false
	}
	data, err := r.env.fs().ReadFile(f.Path)
	if err != nil {
		r.warn("%s: cannot read: %v", f.Path, err)
		return "", false
	}
	r.seen[real] = true
	r.files = append(r.files, f)
	stack = append(stack[:len(stack):len(stack)], real)

	var out []string
	for _, ln := range cleanLines(string(data)) {
		target, isImport := importTarget(ln.text)
		if !isImport || ln.code {
			out = append(out, ln.text)
			continue
		}
		if text, ok := r.importFile(f.Path, target, stack, depth+1, confined); ok {
			out = append(out, text)
		} else {
			out = append(out, ln.text)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n")), true
}

// importFile resolves an "@target" line of the file importer. Its text comes
// back wrapped in an <imported> tag so a reader sees where it came from. A
// file that cannot be imported gives a warning, and its line stays as written.
// A file that is already included is dropped without a warning: the same text
// twice helps no one.
func (r *reader) importFile(importer, target string, stack []string, depth int, confined bool) (string, bool) {
	p := r.env.tilde(target)
	if !filepath.IsAbs(p) {
		p = filepath.Join(filepath.Dir(importer), p)
	}
	p = filepath.Clean(p)
	switch {
	case depth > MaxImportDepth:
		r.warn("%s: import @%s is deeper than %d levels, skipped", importer, target, MaxImportDepth)
		return "", false
	case !r.env.isFile(p):
		r.warn("%s: import @%s: %s is not a file, skipped", importer, target, p)
		return "", false
	}
	real := r.env.real(p)
	for _, s := range stack {
		if s == real {
			r.warn("%s: import @%s loops back to %s, skipped", importer, target, p)
			return "", false
		}
	}
	if r.seen[real] {
		return "", true // already in the result; the line goes away
	}
	body, ok := r.include(File{Path: p, Origin: Import, ImportedBy: importer}, stack, depth, confined)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("<imported file=%q>\n%s\n</imported>", p, body), true
}

// importTarget reports whether a line is an import: only "@path", with nothing
// else on the line.
func importTarget(line string) (string, bool) {
	t := strings.TrimSpace(line)
	if len(t) < 2 || t[0] != '@' || strings.ContainsAny(t, " \t") {
		return "", false
	}
	return t[1:], true
}

// line is one line of an instruction file. code says it is inside a fenced
// code block, where "@path" is an example and not an import.
type line struct {
	text string
	code bool
}

// cleanLines splits text into lines and drops what other harnesses drop before
// they read instructions: HTML comments, outside fenced code.
func cleanLines(text string) []line {
	var out []line
	inFence, inComment := false, false
	for _, ln := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if !inComment {
			t := strings.TrimSpace(ln)
			if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
				inFence = !inFence
				out = append(out, line{ln, true})
				continue
			}
		}
		if inFence {
			out = append(out, line{ln, true})
			continue
		}
		cleaned, still := stripComments(ln, inComment)
		dropped := (inComment || cleaned != ln) && strings.TrimSpace(cleaned) == ""
		inComment = still
		if !dropped {
			out = append(out, line{cleaned, false})
		}
	}
	return out
}

// stripComments removes "<!-- ... -->" from one line. in says the line starts
// inside a comment; the result says whether the line ends inside one.
func stripComments(ln string, in bool) (string, bool) {
	var b strings.Builder
	for ln != "" {
		if in {
			i := strings.Index(ln, "-->")
			if i < 0 {
				return b.String(), true
			}
			ln, in = ln[i+3:], false
			continue
		}
		i := strings.Index(ln, "<!--")
		if i < 0 {
			b.WriteString(ln)
			break
		}
		b.WriteString(ln[:i])
		ln, in = ln[i+4:], true
	}
	return b.String(), in
}
