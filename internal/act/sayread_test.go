package act

import (
	"strings"
	"testing"
)

// readSay feeds the chunks and returns the last say and every say it gave.
func readSay(chunks []string) (string, []string) {
	var r SayReader
	var last string
	var steps []string
	for _, c := range chunks {
		if say, grew := r.Feed(c); grew {
			last = say
			steps = append(steps, say)
		}
	}
	return last, steps
}

func TestSayReaderReadsTheSayWhereverTheReplyIsCut(t *testing.T) {
	cases := []struct{ name, reply, want string }{
		{"plain", `{"say":"hi there","actions":[],"more":false}`, "hi there"},
		{"escapes", `{"say":"a\nb\"c\\d\u00e9\ud83d\ude00 é"}`, "a\nb\"c\\dé😀 é"},
		{"say after another member", `{"actions":[{"kind":"run","cmd":"echo \"say\":\"no\""}],"say":"yes"}`, "yes"},
		{"a fence first", "```json\n{\"say\":\"x\"}\n```", "x"},
		{"spaces", "{ \"say\" :  \"spaced\" }", "spaced"},
		{"no object", "just words", ""},
		{"say is not a string", `{"say":5,"more":false}`, ""},
		{"no say", `{"actions":[]}`, ""},
	}
	for _, tc := range cases {
		whole, _ := readSay([]string{tc.reply})
		if whole != tc.want {
			t.Errorf("%s: whole = %q, want %q", tc.name, whole, tc.want)
		}
		var bytes []string
		for i := 0; i < len(tc.reply); i++ {
			bytes = append(bytes, tc.reply[i:i+1])
		}
		last, steps := readSay(bytes)
		if last != tc.want {
			t.Errorf("%s: byte by byte = %q, want %q", tc.name, last, tc.want)
		}
		prev := ""
		for _, s := range steps {
			if !strings.HasPrefix(s, prev) || strings.ContainsRune(s, '\uFFFD') {
				t.Errorf("%s: step %q does not extend %q whole", tc.name, s, prev)
			}
			prev = s
		}
	}
}

func TestSayReaderGrowsAsChunksArrive(t *testing.T) {
	_, steps := readSay([]string{`{"say":"hel`, `lo wor`, `ld","act`, `ions":[]}`})
	want := []string{"hel", "hello wor", "hello world"}
	if strings.Join(steps, "|") != strings.Join(want, "|") {
		t.Errorf("steps = %q, want %q", steps, want)
	}
}
