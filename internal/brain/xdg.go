package brain

import "path/filepath"

// XDGDir is omabrain's folder in an XDG base directory: the folder the
// variable env names, or rel in home when it is unset. The XDG specification
// says a variable with a relative path is invalid and must be ignored, so
// that omabrain does not write into whatever folder it was started in. ""
// means there is no folder: neither the variable nor a home.
func XDGDir(getenv func(string) string, home, env, rel string) string {
	switch dir := getenv(env); {
	case filepath.IsAbs(dir):
		return filepath.Join(dir, "omabrain")
	case home != "":
		return filepath.Join(home, rel, "omabrain")
	}
	return ""
}
