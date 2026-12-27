package layer

import (
	"slices"
	"testing"
)

func TestImageRefs(t *testing.T) {
	t.Parallel()
	for text, want := range map[string][]string{
		"/tmp/a.png what is this":              {"/tmp/a.png"},
		"what is in ~/shots/a.JPG?":            {"~/shots/a.JPG"},
		"compare a.png, b.jpeg; and (c.webp).": {"a.png", "b.jpeg", "c.webp"},
		"look at \"my shot.gif\" please":       {"my shot.gif", "shot.gif"},
		"see '/x y/a.png' and `b c.png`":       {"/x y/a.png", "b c.png", "y/a.png", "c.png"},
		"what's in a.png, isn't it":            {"a.png"},
		"a.png and a.png again":                {"a.png"},
		"no picture: a.pngx, a.pdf, png":       nil,
		"":                                     nil,
	} {
		if got := ImageRefs(text); !slices.Equal(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// A line that starts with a picture is a request, even where the file could be
// run; a command with a picture as its argument stays a shell line.
func TestAPictureFirstIsARequest(t *testing.T) {
	t.Parallel()
	lk := anyProgram{}
	for line, want := range map[string]Kind{
		"/tmp/a.png explain this": Brain,
		"shot.PNG explain error":  Brain,
		"~/a.jpg":                 Brain,
		"magick a.png b.jpg":      Shell,
		"ls x.png":                Shell,
		"! a.png":                 Shell,
	} {
		if got := Classify(line, lk); got.Kind != want {
			t.Errorf("%q is %v, want %v", line, got.Kind, want)
		}
	}
}

// anyProgram takes every word for a program.
type anyProgram struct{}

func (anyProgram) IsCommand(string) bool { return false }
func (anyProgram) IsProgram(string) bool { return true }
func (anyProgram) IsPath(string) bool    { return true }
