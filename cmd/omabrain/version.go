package main

import (
	"regexp"
	"runtime/debug"
)

// pseudoVersion is the version go makes up for a commit with no tag.
var pseudoVersion = regexp.MustCompile(`\d{14}-[0-9a-f]{12}`)

// buildVersion is the version and the commit the binary was built from, as go
// recorded them.
func buildVersion() (version, commit string) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev", ""
	}
	return versionOf(info)
}

// versionOf is "dev" for a build of no tagged version, with no commit when go
// recorded none (go run), and a "+" after a commit with changes on it.
func versionOf(info *debug.BuildInfo) (version, commit string) {
	version = info.Main.Version
	if version == "" || version == "(devel)" || pseudoVersion.MatchString(version) {
		version = "dev"
	}
	changed := ""
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision":
			commit = s.Value[:min(7, len(s.Value))]
		case s.Key == "vcs.modified" && s.Value == "true":
			changed = "+"
		}
	}
	if commit != "" {
		commit += changed
	}
	return version, commit
}
