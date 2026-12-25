package layer

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/bmaltais/omabrain/internal/modelfact"
)

// Prompt is the system text for one working folder, with what it was built
// from. It never changes once built: a new Prompt replaces it.
type Prompt struct {
	Dir          string // the working folder, cleaned
	Text         string // the base text, instructions, skill catalog and agent catalog
	Instructions Instructions
	Catalog      Catalog // every skill found, the user-only ones too
	Agents       AgentCatalog
	Warnings     []string // every problem of the load, ones told before included
	// Bytes of each part of Text, without the blank lines between them.
	BaseBytes, InstructionBytes, CatalogBytes, AgentBytes int

	stamps map[string]stamp // what the files were when this was built
}

// With is the text with another base: base, then the instructions, skill
// catalog and agent catalog this prompt was built with.
func (p *Prompt) With(base string) string {
	rest := strings.TrimPrefix(p.Text[min(p.BaseBytes, len(p.Text)):], "\n\n")
	if rest == "" {
		return base
	}
	return base + "\n\n" + rest
}

// Tokens estimates the size of the text in tokens: bytes divided by four.
func (p *Prompt) Tokens() int { return modelfact.EstimateTokens(p.Text) }

// Context is the report of /context and --context: the files read, the skills
// and the size of the system text.
func (p *Prompt) Context() string {
	var b strings.Builder
	fmt.Fprintf(&b, "system text for %s: %d bytes, about %d tokens (base %d, instructions %d, skill catalog %d, agent catalog %d)\n",
		p.Dir, len(p.Text), p.Tokens(), p.BaseBytes, p.InstructionBytes, p.CatalogBytes, p.AgentBytes)
	if len(p.Instructions.Files) == 0 {
		b.WriteString("instruction files: none read\n")
	} else {
		fmt.Fprintf(&b, "instruction files read (%d):\n", len(p.Instructions.Files))
		for _, f := range p.Instructions.Files {
			if f.Origin == Import {
				fmt.Fprintf(&b, "  import  %s (from %s)\n", f.Path, f.ImportedBy)
			} else {
				fmt.Fprintf(&b, "  %-7s %s\n", f.Origin, f.Path)
			}
		}
	}
	all, shown := len(p.Catalog.Skills), p.Catalog.Shown()
	fmt.Fprintf(&b, "skills: %d found, %d in the catalog, %d user-only (run by /name)", all, shown, all-shown)
	if n := p.Catalog.FromPlugins(); n > 0 {
		fmt.Fprintf(&b, "; %d from plugins", n)
	}
	fmt.Fprintf(&b, "\nagents: %d available to routed child turns", len(p.Agents.Agents))
	for _, w := range p.Warnings {
		b.WriteString("\nwarning: " + w)
	}
	return b.String()
}

// stamp is how a file or folder looked: whether it was there, its time and its size.
type stamp struct {
	exists bool
	nanos  int64
	size   int64
}

// Composer builds the Prompt of a working folder and keeps it, so the text
// stays the same from turn to turn and a live process that has it as its
// system text is not restarted. For rebuilds only when the folder is another
// one, or a file the text came from has changed. Safe for concurrent use.
type Composer struct {
	Env  Env
	Base string // the first part of every text, such as act.System

	mu   sync.Mutex
	cur  *Prompt
	told map[string]bool // warnings already reported
}

// NewComposer is a Composer that puts base before the instructions and skills.
func NewComposer(env Env, base string) *Composer {
	return &Composer{Env: env, Base: base, told: map[string]bool{}}
}

// For is the prompt of workdir. It is the one held when workdir is the same
// and nothing it was built from has changed (a file that was read, a file
// that could have been read, a skills folder, a SKILL.md: a stat of each, no
// read).
// Otherwise it is built again. It never fails: a load error is a warning, and
// the text then holds what could be read. fresh lists the warnings not given
// by an earlier call, so each is told once.
func (c *Composer) For(workdir string) (p *Prompt, fresh []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.told == nil {
		c.told = map[string]bool{}
	}
	dir := filepath.Clean(workdir)
	if c.cur == nil || c.cur.Dir != dir || c.changed(c.cur) {
		c.cur = c.build(dir)
	}
	for _, w := range c.cur.Warnings {
		if !c.told[w] {
			c.told[w] = true
			fresh = append(fresh, w)
		}
	}
	return c.cur, fresh
}

// Current is the prompt built last, or nil before the first For. It does no
// file access, so the terminal can ask it for every line typed.
func (c *Composer) Current() *Prompt {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

// Skill is the skill of that name in the prompt built last, user-only ones too.
func (c *Composer) Skill(name string) (Skill, bool) {
	if p := c.Current(); p != nil {
		return p.Catalog.Lookup(name)
	}
	return Skill{}, false
}

func (c *Composer) changed(p *Prompt) bool {
	for path, was := range p.stamps {
		if c.Env.stamp(path) != was {
			return true
		}
	}
	return false
}

func (c *Composer) build(dir string) *Prompt {
	p := &Prompt{Dir: dir}
	var err error
	if p.Instructions, err = LoadInstructions(c.Env, dir); err != nil {
		p.Warnings = append(p.Warnings, "instructions: "+err.Error())
	}
	if p.Catalog, err = LoadSkills(c.Env, dir); err != nil {
		p.Warnings = append(p.Warnings, "skills: "+err.Error())
	}
	if p.Agents, err = LoadAgents(c.Env, dir); err != nil {
		p.Warnings = append(p.Warnings, "agents: "+err.Error())
	}
	p.Warnings = append(p.Warnings, p.Instructions.Warnings...)
	p.Warnings = append(p.Warnings, p.Catalog.Warnings...)
	p.Warnings = append(p.Warnings, p.Agents.Warnings...)
	catalog := p.Catalog.Render()
	agents := p.Agents.Render()
	p.BaseBytes, p.InstructionBytes, p.CatalogBytes, p.AgentBytes = len(c.Base), len(p.Instructions.Text), len(catalog), len(agents)
	var parts []string
	for _, s := range []string{c.Base, p.Instructions.Text, catalog, agents} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	p.Text = strings.Join(parts, "\n\n")
	p.stamps = map[string]stamp{}
	for _, path := range c.watched(dir, p) {
		p.stamps[path] = c.Env.stamp(path)
	}
	return p
}

// watched lists what the text depends on: the files read, the places a file
// could appear (each instruction file name in each folder of the chain, and
// the skills folders), the SKILL.md of each folder in them, and the files that
// say which plugins are installed and enabled.
func (c *Composer) watched(dir string, p *Prompt) []string {
	var paths []string
	if v := c.Env.envGetenv(VaultVar); v != "" {
		paths = append(paths, filepath.Join(v, vaultManual))
	}
	if c.Env.Home != "" {
		paths = append(paths, filepath.Join(c.Env.Home, ".agents", "AGENTS.md"), filepath.Join(c.Env.Home, ".claude", "CLAUDE.md"))
	}
	chain, err := c.Env.chain(dir)
	if err != nil {
		chain = []string{dir}
	}
	for _, d := range chain {
		for _, n := range []string{"AGENTS.md", "CLAUDE.md", "CLAUDE.local.md"} {
			paths = append(paths, filepath.Join(d, n))
		}
	}
	installed, settings := pluginFiles(c.Env, chain)
	if installed != "" {
		paths = append(paths, installed)
		paths = append(paths, settings...)
	}
	for _, r := range skillRoots(c.Env, chain) {
		paths = append(paths, r.dir)
		// Every SKILL.md, even one that was skipped: fixing it brings the skill in.
		entries, _ := c.Env.fs().ReadDir(r.dir)
		for _, e := range entries {
			paths = append(paths, filepath.Join(r.dir, e.Name(), "SKILL.md"))
		}
	}
	for _, r := range agentRoots(c.Env, chain) {
		paths = append(paths, r.dir)
		entries, _ := c.Env.fs().ReadDir(r.dir)
		for _, e := range entries {
			if strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
				paths = append(paths, filepath.Join(r.dir, e.Name()))
			}
		}
	}
	for _, f := range p.Instructions.Files {
		paths = append(paths, f.Path)
	}
	return paths
}

// stamp looks at a path, following links.
func (e Env) stamp(path string) stamp {
	st, err := e.fs().Stat(path)
	if err != nil {
		return stamp{}
	}
	return stamp{exists: true, nanos: st.ModTime().UnixNano(), size: st.Size()}
}

// Activate is what the first message of a turn carries when the person runs a
// skill by name: the skill's folder, so that the brain can read its references
// and scripts, then the full text of its SKILL.md.
func (e Env) Activate(s Skill) (string, error) {
	data, err := e.fs().ReadFile(s.Path)
	if err != nil {
		return "", fmt.Errorf("skill %s: %w", s.Name, err)
	}
	return fmt.Sprintf("# Skill: %s\nThe person asked for this skill. Follow it. Its folder is %s: resolve the relative paths in it against that folder.\n\n%s",
		s.Name, filepath.Dir(s.Path), strings.TrimSpace(string(data))), nil
}
