package term

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTermOutput(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "tty"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	in := "a\x1b[A\r\x1b[Jb\x1b[J"
	// The caller is told of its own bytes, not of those written.
	if n, err := (termOutput{f}).Write([]byte(in)); n != len(in) || err != nil {
		t.Fatalf("Write = %d, %v; want %d, nil", n, err, len(in))
	}
	got, err := os.ReadFile(f.Name())
	if want := "a\x1b[A\r\x1b[K\x1b[C\x1b[J\rb\x1b[J"; string(got) != want || err != nil {
		t.Errorf("written %q, %v; want %q", got, err, want)
	}
}
