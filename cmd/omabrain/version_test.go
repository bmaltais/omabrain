package main

import (
	"runtime/debug"
	"testing"
)

func TestVersionOf(t *testing.T) {
	rev := []debug.BuildSetting{{Key: "vcs.revision", Value: "9fd445749a76d447"}, {Key: "vcs.modified", Value: "true"}}
	for _, tc := range []struct {
		main            string
		settings        []debug.BuildSetting
		version, commit string
	}{
		{"v0.0.0-20261217194115-9fd445749a76", rev, "dev", "9fd4457+"},
		{"(devel)", nil, "dev", ""},
		{"v1.2.0", rev[:1], "v1.2.0", "9fd4457"},
	} {
		v, c := versionOf(&debug.BuildInfo{Main: debug.Module{Version: tc.main}, Settings: tc.settings})
		if v != tc.version || c != tc.commit {
			t.Errorf("%s: %q %q, want %q %q", tc.main, v, c, tc.version, tc.commit)
		}
	}
}
