package gitfact

import "testing"

// Describe reads the branch and the changed files of a repository, and reports
// no repository outside one.
func TestDescribe(t *testing.T) {
	dir := repo(t)
	branch, files, ok := Describe(bg, dir)
	if !ok || branch != "main" || files != 0 {
		t.Fatalf("clean repository: %q, %d files, ok %v; want main, 0, true", branch, files, ok)
	}
	write(t, dir, "new.txt", "x\n")
	if _, files, _ := Describe(bg, dir); files != 1 {
		t.Fatalf("one untracked file: %d files, want 1", files)
	}
	if _, _, ok := Describe(bg, t.TempDir()); ok {
		t.Fatal("a folder outside a repository reports one")
	}
}
