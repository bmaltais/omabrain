package outcome

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func line(i int) Line {
	return Line{
		Time:  time.Date(2026, 12, 17, 10, 0, i, 0, time.UTC),
		Role:  "chat",
		Task:  "edit",
		Brain: "claude",
		Model: "haiku", Result: OK,
		Secs: float64(i), TokensIn: i, Cost: 0.25,
	}
}

func TestAppendCreatesFolderAndWritesOneLinePerCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "deep", "outcomes.jsonl")
	for i := 0; i < 3; i++ {
		if err := Append(path, line(i)); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3:\n%s", len(rows), data)
	}
	var back Line
	if err := json.Unmarshal([]byte(rows[2]), &back); err != nil {
		t.Fatal(err)
	}
	if !back.Time.Equal(line(2).Time) || back.Brain != "claude" || back.Secs != 2 {
		t.Errorf("round trip lost data: %+v", back)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
}

func TestLineHasOnlyTheDocumentedFields(t *testing.T) {
	b, _ := json.Marshal(line(1))
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	allowed := map[string]bool{"time": true, "role": true, "task": true, "brain": true, "model": true,
		"effort": true, "result": true, "why": true, "secs": true, "tokens_in": true, "tokens_out": true, "cost": true}
	for k := range m {
		if !allowed[k] {
			t.Errorf("field %q is not in docs/data-model.md", k)
		}
	}
}

func TestRecent(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "none.jsonl")
	if got, err := Recent(missing, 5); err != nil || len(got) != 0 {
		t.Fatalf("missing file: got %v, %v", got, err)
	}

	path := filepath.Join(dir, "o.jsonl")
	for i := 0; i < 10; i++ {
		if err := Append(path, line(i)); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name      string
		n         int
		wantFirst int
		wantLen   int
	}{
		{"the last three, oldest first", 3, 7, 3},
		{"more than the file holds", 50, 0, 10},
		{"exactly the file", 10, 0, 10},
		{"none", 0, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Recent(path, tc.n)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.wantLen {
				t.Fatalf("got %d lines, want %d", len(got), tc.wantLen)
			}
			if tc.wantLen > 0 && got[0].Secs != float64(tc.wantFirst) {
				t.Errorf("first line is %v, want %d", got[0].Secs, tc.wantFirst)
			}
			if tc.wantLen > 0 && got[len(got)-1].Secs != float64(tc.wantFirst+tc.wantLen-1) {
				t.Errorf("last line is %v", got[len(got)-1].Secs)
			}
		})
	}
}

func TestRecentSkipsATornLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "o.jsonl")
	_ = Append(path, line(1))
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.WriteString(`{"time":"2026-12-17T10:00:09Z","bra` + "\n")
	_ = f.Close()
	_ = Append(path, line(2))
	got, err := Recent(path, 5)
	if err != nil || len(got) != 2 || got[1].Secs != 2 {
		t.Fatalf("got %v, %v", got, err)
	}
}

// A log far larger than one read chunk: Recent must return the tail and read
// only a few chunks of it, not the whole file.
func TestRecentOfALargeFileReadsOnlyTheTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "o.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// 40000 lines of about 140 bytes: about 5.6 MB, 85 chunks.
	const total = 40000
	var b strings.Builder
	for i := 0; i < total; i++ {
		raw, _ := json.Marshal(line(i))
		b.Write(raw)
		b.WriteByte('\n')
		if b.Len() > 1<<20 {
			_, _ = f.WriteString(b.String())
			b.Reset()
		}
	}
	_, _ = f.WriteString(b.String())
	_ = f.Close()
	fi, _ := os.Stat(path)
	if fi.Size() < 20*chunk {
		t.Fatalf("test file too small: %d bytes", fi.Size())
	}

	got, err := Recent(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 100 || got[0].Secs != total-100 || got[99].Secs != total-1 {
		t.Fatalf("got %d lines, first %v, last %v", len(got), got[0].Secs, got[len(got)-1].Secs)
	}

	// Recent reads from the end: count the bytes it asks for.
	cr := &countingReader{ReaderAt: mustOpen(t, path)}
	again, err := recent(cr, fi.Size(), 100)
	if err != nil || len(again) != 100 {
		t.Fatalf("recent: %v, %d lines", err, len(again))
	}
	if cr.n > 2*chunk {
		t.Errorf("read %d bytes of a %d-byte log for 100 lines", cr.n, fi.Size())
	}
}

type countingReader struct {
	io.ReaderAt
	n int64
}

func (c *countingReader) ReadAt(p []byte, off int64) (int, error) {
	c.n += int64(len(p))
	return c.ReaderAt.ReadAt(p, off)
}

func mustOpen(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestAppendLaterWritesOnlyWhatItSays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outcomes.jsonl")
	at := time.Date(2026, 12, 17, 10, 5, 0, 0, time.UTC)
	if err := AppendLater(path, "20261217-100000-abc", BuildFail, at); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	want := `{"time":"2026-12-17T10:05:00Z","result":"later","turn":"20261217-100000-abc","evidence":"build_fail"}` + "\n"
	if string(data) != want {
		t.Errorf("line\n%s\nwant\n%s", data, want)
	}
	lines, err := Recent(path, 5)
	if err != nil || len(lines) != 1 || lines[0].Result != Later || lines[0].Turn != "20261217-100000-abc" || lines[0].Evidence != BuildFail {
		t.Errorf("read back %+v, %v", lines, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
}

func TestATurnIdIsKept(t *testing.T) {
	l := line(1)
	l.Turn = "t1"
	b, _ := json.Marshal(l)
	if !strings.Contains(string(b), `"turn":"t1"`) {
		t.Errorf("no turn in %s", b)
	}
	b, _ = json.Marshal(line(1))
	if strings.Contains(string(b), "turn") || strings.Contains(string(b), "evidence") {
		t.Errorf("an old line grew fields: %s", b)
	}
}
