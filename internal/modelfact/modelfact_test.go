package modelfact

import (
	"strings"
	"testing"
)

func TestMapEffort(t *testing.T) {
	t.Parallel()
	all := []string{"low", "medium", "high", "xhigh", "max"}
	tests := []struct {
		name     string
		accepted []string
		want     string
		got      string
	}{
		{"no request", all, "", ""},
		{"below all accepted: the lowest", all, "none", "low"},
		{"minimal: the lowest", all, "minimal", "low"},
		{"exact", all, "high", "high"},
		{"top", all, "max", "max"},
		{"between: down, never up", []string{"low", "xhigh"}, "high", "low"},
		{"medium between low and xhigh", []string{"low", "xhigh"}, "medium", "low"},
		{"above all accepted: the highest", []string{"low", "medium"}, "max", "medium"},
		{"unordered list", []string{"xhigh", "low", "high"}, "xhigh", "xhigh"},
		{"unordered list, between", []string{"xhigh", "low"}, "high", "low"},
		{"no efforts listed", nil, "high", ""},
	}
	for _, tc := range tests {
		got, err := MapEffort(tc.accepted, tc.want)
		if err != nil || got != tc.got {
			t.Errorf("%s: MapEffort(%v, %q) = %q, %v; want %q", tc.name, tc.accepted, tc.want, got, err, tc.got)
		}
	}
	if _, err := MapEffort(all, "ludicrous"); err == nil {
		t.Error("an unknown effort must fail")
	}
}

func TestEstimateTokensIsBytesOverFourRoundedUp(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]int{"": 0, "a": 1, "abcd": 1, "abcde": 2, strings.Repeat("x", 400): 100} {
		if got := EstimateTokens(text); got != want {
			t.Errorf("EstimateTokens(%d bytes) = %d, want %d", len(text), got, want)
		}
	}
}

func TestRetiredHintNamesTheNativeProfile(t *testing.T) {
	t.Parallel()
	for name, native := range map[string]string{"claude": "claude-native", "grok": "grok-native"} {
		if hint := RetiredHint(name); !strings.Contains(hint, `"`+native+`"`) {
			t.Errorf("RetiredHint(%q) = %q, want it to name %q", name, hint, native)
		}
	}
	for _, name := range []string{"", "claude-native", "sonnet"} {
		if hint := RetiredHint(name); hint != "" {
			t.Errorf("RetiredHint(%q) = %q, want none", name, hint)
		}
	}
}
