package layer

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// Claude Code plugins, read the way Claude Code reads them: the plugins that
// are installed (~/.claude/plugins/installed_plugins.json) and enabled
// (`enabledPlugins` of the settings files) each add the skills of their
// `skills/` folder, named "<plugin>:<skill>". Nothing is written, and a file
// that is missing or does not read as expected is skipped without a word: the
// plugins are Claude Code's, so a state that omabrain does not understand is
// not the person's to fix here.

// pluginInstall is one entry of installed_plugins.json for a plugin.
type pluginInstall struct {
	Scope       string `json:"scope"` // "user", "project" or "local"
	ProjectPath string `json:"projectPath"`
	InstallPath string `json:"installPath"`
}

// pluginFiles lists the files that decide which plugins load: the installed
// list, then the settings of the user, and of each folder of the chain from
// the root down (the later wins).
func pluginFiles(env Env, chain []string) (installed string, settings []string) {
	if env.Home == "" {
		return "", nil
	}
	installed = filepath.Join(env.Home, ".claude", "plugins", "installed_plugins.json")
	settings = []string{filepath.Join(env.Home, ".claude", "settings.json")}
	for _, d := range chain {
		settings = append(settings,
			filepath.Join(d, ".claude", "settings.json"), filepath.Join(d, ".claude", "settings.local.json"))
	}
	return installed, settings
}

// readJSON decodes a file into v, and says whether it could.
func (e Env) readJSON(path string, v any) bool {
	data, err := e.fs().ReadFile(path)
	return err == nil && json.Unmarshal(data, v) == nil
}

// enabledPlugins merges `enabledPlugins` of the settings files: a plugin is
// enabled when the nearest file that names it says true. A plugin that no file
// names is not enabled.
func enabledPlugins(env Env, files []string) map[string]bool {
	on := map[string]bool{}
	for _, f := range files {
		var s struct {
			Enabled map[string]any `json:"enabledPlugins"`
		}
		if !env.readJSON(f, &s) {
			continue
		}
		for k, v := range s.Enabled {
			if b, ok := v.(bool); ok {
				on[k] = b
			}
		}
	}
	return on
}

// pluginRoots lists the `skills/` folders of the installed plugins that are
// enabled for the project of chain, each with its plugin's name as prefix.
func pluginRoots(env Env, chain []string) []skillRoot {
	installedFile, settings := pluginFiles(env, chain)
	if installedFile == "" {
		return nil
	}
	var installed struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if !env.readJSON(installedFile, &installed) {
		return nil
	}
	enabled := enabledPlugins(env, settings)
	keys := make([]string, 0, len(installed.Plugins))
	for k := range installed.Plugins {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var roots []skillRoot
	for _, key := range keys {
		name, _, _ := strings.Cut(key, "@")
		if name == "" || !enabled[key] {
			continue
		}
		var entries []pluginInstall
		if json.Unmarshal(installed.Plugins[key], &entries) != nil {
			var one pluginInstall // an older file has one entry, not a list
			if json.Unmarshal(installed.Plugins[key], &one) != nil {
				continue
			}
			entries = []pluginInstall{one}
		}
		for _, in := range entries {
			if !pluginApplies(in, chain) || !filepath.IsAbs(in.InstallPath) || !env.isDir(in.InstallPath) {
				continue
			}
			roots = append(roots, skillRoot{dir: filepath.Join(in.InstallPath, "skills"), scope: ScopePlugin, prefix: name})
			break
		}
	}
	return roots
}

// pluginApplies says whether an install is for this project: a user install is
// for every project, a project or local one only for the project it names.
func pluginApplies(in pluginInstall, chain []string) bool {
	switch in.Scope {
	case "", "user":
		return true
	}
	return in.ProjectPath != "" && slices.Contains(chain, filepath.Clean(in.ProjectPath))
}
