package layer

import (
	"path/filepath"
	"strings"
	"testing"
)

// paths returns the paths of files, relative to root.
func relFiles(root string, files []File) []string {
	var out []string
	for _, f := range files {
		out = append(out, strings.TrimPrefix(f.Path, root+"/"))
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestInstructionsFiles(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		links map[string]string
		work  string   // relative to the temp dir
		want  []string // files read, in order
	}{
		{
			name: "nested files, nearest last",
			files: map[string]string{
				"home/repo/.git/HEAD": "", "home/repo/AGENTS.md": "root",
				"home/repo/pkg/AGENTS.md": "pkg", "home/repo/pkg/sub/AGENTS.md": "sub",
				"home/AGENTS.md": "above the repo is not read",
			},
			work: "home/repo/pkg/sub",
			want: []string{"home/repo/AGENTS.md", "home/repo/pkg/AGENTS.md", "home/repo/pkg/sub/AGENTS.md"},
		},
		{
			name: "a folder with no file in the middle is skipped",
			files: map[string]string{
				"home/repo/.git/HEAD": "", "home/repo/AGENTS.md": "root", "home/repo/a/b/AGENTS.md": "b",
			},
			work: "home/repo/a/b",
			want: []string{"home/repo/AGENTS.md", "home/repo/a/b/AGENTS.md"},
		},
		{
			name: "CLAUDE.md when a folder has no AGENTS.md",
			files: map[string]string{
				"home/repo/.git/HEAD": "", "home/repo/CLAUDE.md": "claude root", "home/repo/pkg/AGENTS.md": "pkg",
				"home/repo/pkg/CLAUDE.md": "ignored: the folder has an AGENTS.md",
			},
			work: "home/repo/pkg",
			want: []string{"home/repo/CLAUDE.md", "home/repo/pkg/AGENTS.md"},
		},
		{
			name: "a worktree's .git file marks the root",
			files: map[string]string{
				"home/wt/.git": "gitdir: elsewhere", "home/wt/AGENTS.md": "wt", "home/AGENTS.md": "no",
			},
			work: "home/wt",
			want: []string{"home/wt/AGENTS.md"},
		},
		{
			name: "no repository: from the home folder down",
			files: map[string]string{
				"home/AGENTS.md": "home", "home/a/AGENTS.md": "a", "home/a/b/AGENTS.md": "b", "AGENTS.md": "above home",
			},
			work: "home/a/b",
			want: []string{"home/AGENTS.md", "home/a/AGENTS.md", "home/a/b/AGENTS.md"},
		},
		{
			name: "no repository, outside the home folder: the working folder alone",
			files: map[string]string{
				"home/": "", "srv/AGENTS.md": "up", "srv/app/AGENTS.md": "app",
			},
			work: "srv/app",
			want: []string{"srv/app/AGENTS.md"},
		},
		{
			name: "both globals, then the project",
			files: map[string]string{
				"home/.agents/AGENTS.md": "g1", "home/.claude/CLAUDE.md": "g2",
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "r",
			},
			work: "home/r",
			want: []string{"home/.agents/AGENTS.md", "home/.claude/CLAUDE.md", "home/r/AGENTS.md"},
		},
		{
			name:  "a global that links to the other is read once",
			files: map[string]string{"home/.agents/AGENTS.md": "g", "home/r/.git/HEAD": ""},
			links: map[string]string{"home/.claude/CLAUDE.md": "home/.agents/AGENTS.md"},
			work:  "home/r",
			want:  []string{"home/.agents/AGENTS.md"},
		},
		{
			name:  "the other way round: the link comes first",
			files: map[string]string{"home/.claude/CLAUDE.md": "g", "home/r/.git/HEAD": ""},
			links: map[string]string{"home/.agents/AGENTS.md": "home/.claude/CLAUDE.md"},
			work:  "home/r",
			want:  []string{"home/.agents/AGENTS.md"},
		},
		{
			name:  "only one global exists",
			files: map[string]string{"home/.claude/CLAUDE.md": "g", "home/r/.git/HEAD": ""},
			work:  "home/r",
			want:  []string{"home/.claude/CLAUDE.md"},
		},
		{
			name:  "a project file that links to a global is read once",
			files: map[string]string{"home/.agents/AGENTS.md": "g", "home/r/.git/HEAD": ""},
			links: map[string]string{"home/r/AGENTS.md": "home/.agents/AGENTS.md"},
			work:  "home/r",
			want:  []string{"home/.agents/AGENTS.md"},
		},
		{
			name: "CLAUDE.local.md follows the main file of its folder",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "root", "home/r/CLAUDE.local.md": "root, private",
				"home/r/pkg/CLAUDE.md": "pkg", "home/r/pkg/CLAUDE.local.md": "pkg, private",
				"home/r/pkg/sub/CLAUDE.local.md": "a local file alone",
			},
			work: "home/r/pkg/sub",
			want: []string{"home/r/AGENTS.md", "home/r/CLAUDE.local.md", "home/r/pkg/CLAUDE.md", "home/r/pkg/CLAUDE.local.md", "home/r/pkg/sub/CLAUDE.local.md"},
		},
		{
			name:  "a global CLAUDE.local.md is not read",
			files: map[string]string{"home/.claude/CLAUDE.local.md": "no", "home/r/.git/HEAD": "", "home/r/AGENTS.md": "r"},
			work:  "home/r",
			want:  []string{"home/r/AGENTS.md"},
		},
		{
			name:  "nothing to read",
			files: map[string]string{"home/r/.git/HEAD": ""},
			work:  "home/r",
			want:  nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, tc.files, tc.links)
			env := Env{Home: filepath.Join(root, "home")}
			got, err := LoadInstructions(env, filepath.Join(root, tc.work))
			if err != nil {
				t.Fatal(err)
			}
			if rel := relFiles(root, got.Files); !eq(rel, tc.want) {
				t.Errorf("files = %v, want %v", rel, tc.want)
			}
			if len(got.Warnings) != 0 {
				t.Errorf("warnings: %v", got.Warnings)
			}
		})
	}
}

func TestInstructionsTextOrderAndSource(t *testing.T) {
	root := tree(t, map[string]string{
		"home/.claude/CLAUDE.md": "GLOBAL",
		"home/r/.git/HEAD":       "", "home/r/AGENTS.md": "ROOT", "home/r/p/AGENTS.md": "NEAR",
	}, nil)
	got, err := LoadInstructions(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r/p"))
	if err != nil {
		t.Fatal(err)
	}
	var order []int
	for _, s := range []string{"GLOBAL", "ROOT", "NEAR"} {
		i := strings.Index(got.Text, s)
		if i < 0 {
			t.Fatalf("%s missing from:\n%s", s, got.Text)
		}
		order = append(order, i)
	}
	if !(order[0] < order[1] && order[1] < order[2]) {
		t.Errorf("order wrong: %v\n%s", order, got.Text)
	}
	want := `<instructions file="` + filepath.Join(root, "home/r/p/AGENTS.md") + `">` + "\nNEAR\n</instructions>"
	if !strings.Contains(got.Text, want) {
		t.Errorf("source tag missing, want %q in:\n%s", want, got.Text)
	}
	if !strings.HasPrefix(got.Text, instructionsPreamble) {
		t.Errorf("no preamble:\n%s", got.Text)
	}
}

func TestInstructionsEmptyText(t *testing.T) {
	// The owner's ~/.agents/AGENTS.md is only a comment: listed as read, no text.
	root := tree(t, map[string]string{
		"home/.agents/AGENTS.md": "<!-- nothing here -->\n", "home/r/.git/HEAD": "",
	}, nil)
	got, err := LoadInstructions(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "" || len(got.Files) != 1 {
		t.Errorf("text = %q, files = %v", got.Text, got.Files)
	}
}

func TestInstructionsImports(t *testing.T) {
	deep := map[string]string{"home/r/.git/HEAD": ""}
	for i := 0; i <= 7; i++ {
		next := "\n@d" + string(rune('1'+i)) + ".md\n"
		if i == 7 {
			next = ""
		}
		deep["home/r/d"+string(rune('0'+i))+".md"] = "L" + string(rune('0'+i)) + next
	}
	deep["home/r/AGENTS.md"] = "@d1.md"

	tests := []struct {
		name         string
		files        map[string]string
		work         string
		want         []string // substrings of the text, in order
		notWant      []string
		wantFiles    []string
		wantWarnings []string // substrings, one per warning
	}{
		{
			name: "relative to the importing file",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "top\n@docs/a.md\nbottom",
				"home/r/docs/a.md": "A text\n@b.md", "home/r/docs/b.md": "B text",
			},
			work:      "home/r",
			want:      []string{"top", "A text", "B text", "bottom"},
			wantFiles: []string{"home/r/AGENTS.md", "home/r/docs/a.md", "home/r/docs/b.md"},
		},
		{
			name: "an import comes from a nested source tag",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "@x.md", "home/r/x.md": "X",
			},
			work:      "home/r",
			want:      []string{"<imported file=", "x.md\">\nX\n</imported>"},
			wantFiles: []string{"home/r/AGENTS.md", "home/r/x.md"},
		},
		{
			name: "tilde is the home folder",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "@~/notes/n.md", "home/notes/n.md": "NOTE",
			},
			work:      "home/r",
			want:      []string{"NOTE"},
			wantFiles: []string{"home/r/AGENTS.md", "home/notes/n.md"},
		},
		{
			name: "a parent folder",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/sub/CLAUDE.md": "@../shared.md", "home/r/shared.md": "SHARED",
			},
			work:      "home/r/sub",
			want:      []string{"SHARED"},
			wantFiles: []string{"home/r/sub/CLAUDE.md", "home/r/shared.md"},
		},
		{
			name: "an import inside a code fence stays an example",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "```\n@x.md\n```\n~~~\n@x.md\n~~~", "home/r/x.md": "X",
			},
			work:      "home/r",
			want:      []string{"@x.md"},
			notWant:   []string{"<imported"},
			wantFiles: []string{"home/r/AGENTS.md"},
		},
		{
			name: "text after @path on the line is not an import",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "see @x.md for more\n  @x.md extra", "home/r/x.md": "X",
			},
			work:      "home/r",
			want:      []string{"see @x.md for more"},
			notWant:   []string{"<imported"},
			wantFiles: []string{"home/r/AGENTS.md"},
		},
		{
			name: "a missing file warns and keeps its line",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "before\n@nope.md\nafter",
			},
			work:         "home/r",
			want:         []string{"before", "@nope.md", "after"},
			wantFiles:    []string{"home/r/AGENTS.md"},
			wantWarnings: []string{"@nope.md"},
		},
		{
			name: "a folder is not a file",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "@docs", "home/r/docs/x.md": "X",
			},
			work:         "home/r",
			wantFiles:    []string{"home/r/AGENTS.md"},
			wantWarnings: []string{"@docs"},
		},
		{
			name: "a loop between two files",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "ROOT\n@a.md",
				"home/r/a.md": "A\n@b.md", "home/r/b.md": "B\n@a.md",
			},
			work:         "home/r",
			want:         []string{"ROOT", "A", "B"},
			wantFiles:    []string{"home/r/AGENTS.md", "home/r/a.md", "home/r/b.md"},
			wantWarnings: []string{"loops back"},
		},
		{
			name: "a file that imports itself",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "ROOT\n@AGENTS.md",
			},
			work:         "home/r",
			want:         []string{"ROOT"},
			wantFiles:    []string{"home/r/AGENTS.md"},
			wantWarnings: []string{"loops back"},
		},
		{
			name:      "five levels are followed, the sixth is skipped",
			files:     deep,
			work:      "home/r",
			want:      []string{"L1", "L5"},
			notWant:   []string{"L6", "L7"},
			wantFiles: []string{"home/r/AGENTS.md", "home/r/d1.md", "home/r/d2.md", "home/r/d3.md", "home/r/d4.md", "home/r/d5.md"},
			wantWarnings: []string{
				"@d6.md is deeper than 5 levels",
			},
		},
		{
			name: "a file imported twice is included once, without a warning",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "@x.md\nmid\n@x.md", "home/r/x.md": "X-TEXT",
			},
			work:      "home/r",
			want:      []string{"X-TEXT", "mid"},
			wantFiles: []string{"home/r/AGENTS.md", "home/r/x.md"},
		},
		{
			name: "the project file imports what a global read first",
			files: map[string]string{
				"home/.claude/CLAUDE.md": "@../rules.md", "home/rules.md": "RULES",
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "@~/rules.md\nPROJECT",
			},
			work:      "home/r",
			want:      []string{"RULES", "PROJECT"},
			wantFiles: []string{"home/.claude/CLAUDE.md", "home/rules.md", "home/r/AGENTS.md"},
		},
		{
			name: "comments are dropped, including multi-line ones",
			files: map[string]string{
				"home/r/.git/HEAD": "", "home/r/AGENTS.md": "keep <!-- gone --> this\n<!--\nhidden\n@x.md\n-->\nend\n```\n<!-- stays -->\n```",
				"home/r/x.md": "X",
			},
			work:      "home/r",
			want:      []string{"keep  this", "end", "<!-- stays -->"},
			notWant:   []string{"gone", "hidden", "<imported"},
			wantFiles: []string{"home/r/AGENTS.md"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := tree(t, tc.files, nil)
			got, err := LoadInstructions(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, tc.work))
			if err != nil {
				t.Fatal(err)
			}
			at := 0
			for _, s := range tc.want {
				i := strings.Index(got.Text[at:], s)
				if i < 0 {
					t.Errorf("%q missing (or out of order) in:\n%s", s, got.Text)
					continue
				}
				at += i
			}
			for _, s := range tc.notWant {
				if strings.Contains(got.Text, s) {
					t.Errorf("%q should not be in:\n%s", s, got.Text)
				}
			}
			if rel := relFiles(root, got.Files); !eq(rel, tc.wantFiles) {
				t.Errorf("files = %v, want %v", rel, tc.wantFiles)
			}
			if len(got.Warnings) != len(tc.wantWarnings) {
				t.Fatalf("warnings = %q, want %d", got.Warnings, len(tc.wantWarnings))
			}
			for i, w := range tc.wantWarnings {
				if !strings.Contains(got.Warnings[i], w) {
					t.Errorf("warning %d = %q, want it to contain %q", i, got.Warnings[i], w)
				}
			}
		})
	}
}

func TestInstructionsFileOrigins(t *testing.T) {
	root := tree(t, map[string]string{
		"home/.claude/CLAUDE.md": "@../x.md", "home/x.md": "X", "home/r/.git/HEAD": "", "home/r/AGENTS.md": "r",
	}, nil)
	got, err := LoadInstructions(Env{Home: filepath.Join(root, "home")}, filepath.Join(root, "home/r"))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		o  Origin
		by string
	}{{Global, ""}, {Import, filepath.Join(root, "home/.claude/CLAUDE.md")}, {Project, ""}}
	if len(got.Files) != len(want) {
		t.Fatalf("files = %v", got.Files)
	}
	for i, w := range want {
		if got.Files[i].Origin != w.o || got.Files[i].ImportedBy != w.by {
			t.Errorf("file %d = %+v, want origin %v by %q", i, got.Files[i], w.o, w.by)
		}
	}
}

func TestInstructionsBadWorkdir(t *testing.T) {
	root := tree(t, map[string]string{"home/f": ""}, nil)
	env := Env{Home: filepath.Join(root, "home")}
	for _, w := range []string{"relative/dir", filepath.Join(root, "missing"), filepath.Join(root, "home/f")} {
		if _, err := LoadInstructions(env, w); err == nil {
			t.Errorf("workdir %q: no error", w)
		}
	}
}

func TestInstructionsVault(t *testing.T) {
	root := tree(t, map[string]string{
		"home/.claude/CLAUDE.md": "GLOBAL", "home/r/.git/HEAD": "", "home/r/AGENTS.md": "r",
		"vault/_CLAUDE.md": "VAULT MANUAL",
	}, nil)
	vault := filepath.Join(root, "vault")
	env := Env{Home: filepath.Join(root, "home"), Getenv: func(string) string { return vault }}
	got, err := LoadInstructions(env, filepath.Join(root, "home/r"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) == 0 || got.Files[0].Origin != Vault || got.Files[0].Path != filepath.Join(vault, "_CLAUDE.md") {
		t.Errorf("first file = %+v, want the vault manual", got.Files[0])
	}
	if !strings.Contains(got.Text, "VAULT MANUAL") {
		t.Errorf("the manual is not in the text:\n%s", got.Text)
	}
	var vi, gi int
	for i, f := range got.Files {
		if f.Origin == Vault {
			vi = i
		}
		if f.Origin == Global {
			gi = i
		}
	}
	if vi > gi {
		t.Errorf("the vault manual comes after the global files: %v", relFiles(root, got.Files))
	}

	// A variable that names no manual is a warning, not a failure.
	env2 := Env{Home: filepath.Join(root, "home"), Getenv: func(string) string { return filepath.Join(root, "no-such-vault") }}
	got2, err := LoadInstructions(env2, filepath.Join(root, "home/r"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got2.Files) != 2 || got2.Files[0].Origin != Global {
		t.Errorf("files = %v, want the global file and the project file", got2.Files)
	}
	if len(got2.Warnings) != 1 {
		t.Errorf("warnings = %v, want one", got2.Warnings)
	}
}
