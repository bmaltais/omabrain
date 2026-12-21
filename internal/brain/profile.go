package brain

import (
	"cmp"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

//go:embed profiles/*.toml
var shipped embed.FS

// Profile describes one agent CLI (docs/brains.md).
type Profile struct {
	// Base names a shipped profile that this one starts from: every field this
	// profile sets replaces the base's whole, and the rest is the base's
	// (copilot-native shares the catalog of copilot).
	Base string `toml:"base"`
	// Mode is "" for a CLI that is a transport only (every tool off, omabrain
	// drives its own action loop), or "native" for one that runs its own tools in
	// a kept-open process, which omabrain approves, records and shows (docs/brains.md,
	// "Native tools"). A native profile has no tools-off lock and no self-check.
	Mode string `toml:"mode"`
	// Account is the provider whose sign-in the CLI uses, when it is not the
	// profile's name (copilot-native signs in as copilot).
	Account    string   `toml:"account"`
	Exe        string   `toml:"exe"`
	Live       bool     `toml:"live"`
	Vision     bool     `toml:"vision"`
	Argv       []string `toml:"argv"`
	ToolsOff   []string `toml:"tools_off"`
	Format     []string `toml:"format"`
	ModelArgv  []string `toml:"model_argv"`
	EffortArgv []string `toml:"effort_argv"`
	Efforts    []string `toml:"efforts"`
	Models     []string `toml:"models"`
	// DefaultModel is the model of a call that names none (no pin, no --model,
	// no model in the brain's spec). The tools-off self-check runs on the model
	// of the call about to run, so on this one for such a call. With none set, the CLI would run
	// its own default, which omabrain does not choose; a profile with a
	// `model_argv` should set one (docs/brains.md, "Which model runs").
	DefaultModel string `toml:"default_model"`
	Window       int    `toml:"window"` // the CLI's context window in tokens; 0 means unknown
	// PromptBytes is the longest prompt the CLI shows the model in full, in
	// bytes; 0 means no limit. grok shows a longer one as an excerpt and a
	// path to the whole in its session folder, which goes with the call.
	PromptBytes int `toml:"prompt_bytes"`
	// ThinkingArgv is added to the command of a call that asks for the CLI's
	// thinking to be sent (Request.Thinking). A CLI that sends it always, or
	// never, has none.
	ThinkingArgv []string `toml:"thinking_argv"`
	// AgentsArgv is added to the command of a call that carries agent
	// definitions (Request.Agents); its {agents} hole is their JSON object, as
	// claude's `--agents` takes it. A CLI with no such flag has none.
	AgentsArgv []string `toml:"agents_argv"`

	// ModelEfforts lists the efforts of a model that takes others than Efforts
	// (an empty list: the model takes no effort word at all).
	ModelEfforts map[string][]string `toml:"model_efforts"`
	// Dialect is the wire protocol the CLI speaks on its stdin and stdout
	// (GLOSSARY.md, "dialect"): "claude" (stream-json, one user line for each
	// message) or "acp" (the Agent Client Protocol: omabrain starts the session
	// and sends each prompt as a session/prompt request). "" is the plain arm,
	// which of the shipped profiles only grok's text-only form is.
	Dialect string `toml:"dialect"`
	// Stdin is what a plain arm reads on stdin: "text" (the prompt as it is) or
	// "" (nothing: the prompt is in a file of Files).
	Stdin string `toml:"stdin"`
	// ACPEvents are the session events the CLI is asked to send over ACP (copilot's
	// `github.com/copilot/sessionEvent` notifications): the ones that carry the
	// skills, MCP servers, tools, usage and cost that the plain ACP stream lacks.
	ACPEvents []string `toml:"acp_events"`
	// Files are written in the call's empty folder before the CLI starts: a path
	// relative to the folder, and its text with the holes {system} and {prompt}.
	Files map[string]string `toml:"files"`
	// PromptPrefix starts the prompt: a CLI that reads the prompt text itself
	// (grok runs `/name` as a skill) gets a first line that is no command.
	PromptPrefix string `toml:"prompt_prefix"`
	// EscapeAt is put after every `@` in the prompt and the system text, and
	// taken out of the answer: grok and copilot attach any `@path` they find.
	// "" leaves the text alone.
	EscapeAt string `toml:"escape_at"`
	// Env is set in the child's environment. The child gets nothing else of
	// ours but the names of cleanEnvKeep and EnvPass (docs/brains.md, "The
	// environment of a call").
	Env     map[string]string `toml:"env"`
	EnvPass []string          `toml:"env_pass"`
	// Private names variables that point, in each call, at a new folder inside
	// the call folder (the value is its path there, such as "home"), so that
	// the CLI's home and config folders are empty and the person's skills,
	// MCP servers, hooks and settings are not there to load.
	Private map[string]string `toml:"private"`
	// Login lists the files of the person's own folders that the CLI needs to
	// be signed in. Each is copied into its private folder before the call and
	// copied back when the CLI changed it and left a whole JSON object (a login
	// file is one), under the login lock (private.go). A login from the keyring
	// is never copied back, and a copy whose source is gone is removed.
	Login []LoginFile `toml:"login"`
	// ACPSession is the `_meta` of the session/new request of an ACP CLI: each
	// value has the holes {system} (the system text) and is a string (grok's
	// `rules` adds to its own system prompt; it has no flag or file for it). A key
	// with dots is a path into `_meta`; two keys that share a prefix are not allowed.
	ACPSession map[string]string `toml:"acp_session"`
	// ACPConfig names the ACP config options that set the model and the effort
	// after the session opens, for a CLI whose flags do not (grok's `agent stdio`
	// ignores -m): the keys are "model" and "effort", the values the option ids.
	ACPConfig map[string]string `toml:"acp_config"`
	// GitIdentity gives the CLI's commands the person's git name and email, read
	// from git config in the working folder (gitfact.Identity), for a CLI whose
	// private home hides ~/.gitconfig.
	GitIdentity bool `toml:"git_identity"`
	// DenyTools are the CLI's own tools (their names: grok's `_meta`, agy's top-level `name`; as ACP gives
	// them) that omabrain refuses whatever Approve says, each with its reason: a
	// tool that reaches past the working folder in a way the rule cannot see.
	DenyTools map[string]string `toml:"deny_tools"`
	// Checks are the questions of the tools-off self-check, one for each tool
	// family the CLI has: each asks for a tool, and the stream must show none
	// (docs/brains.md, "Why the tools stay off"). A profile with none is
	// refused: a check with no question would pass any lock.
	Checks []string `toml:"checks"`
	// CheckMaxInput is the most input tokens a check call may report; 0 sets
	// no ceiling. Loaded tool schemas make the input jump (grok: about 2,700
	// to 12,900), so a call over the ceiling shows a lock that did not hold,
	// also for a hosted tool that makes no event.
	CheckMaxInput int `toml:"check_max_input"`
	// ResidualRisk is set on a text-only form (profiles/textonly) of a CLI that
	// has no way to turn its tools off (agy): it is contained instead, so it has
	// no check, the first tool event ends its process, and whoever asks it is
	// told this sentence (docs/safety.md, "Retro").
	ResidualRisk string `toml:"residual_risk"`

	testParse Parser // a test's reader for a CLI that no dialect reads (parseProfile)
}

// LoginFile is a file that signs a CLI in.
type LoginFile struct {
	// From lists the folders of the person's that may hold File; the first that
	// does wins. "$NAME" is the value of a variable of ours (skipped when
	// unset) and "~/" is the home folder.
	From []string `toml:"from"`
	// Keyring is the attributes of the login's entry in the desktop's secret
	// service (`secret-tool lookup ATTR VALUE ...`), for a CLI that keeps its
	// login there and in no file of the person's (agy): when no folder of From
	// has File, the entry's text is written to File in the private folder. It is
	// never written back: a refresh stays in the private copy.
	Keyring []string `toml:"keyring"`
	File    string   `toml:"file"`
	// Into is the folder of the call folder that gets the copy, as Private
	// names it.
	Into string `toml:"into"`
}

// ParseProfile reads a profile from TOML and checks that omabrain can read its
// CLI's stream and that it holds no word that would let the CLI act.
func ParseProfile(data []byte) (Profile, error) { return parseProfile(data, nil) }

// parseProfile is ParseProfile for a test's CLI whose stream parse reads.
func parseProfile(data []byte, parse Parser) (Profile, error) {
	var p Profile
	md, err := toml.Decode(string(data), &p)
	if err != nil {
		return Profile{}, fmt.Errorf("profile: %w", err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		return Profile{}, fmt.Errorf("profile: unknown field %q", un[0].String())
	}
	if p.Base != "" {
		if p, err = fromBase(p, md); err != nil {
			return Profile{}, err
		}
	}
	if p.Exe == "" || len(p.Argv) == 0 {
		return Profile{}, fmt.Errorf("profile: exe and argv are required")
	}
	p.testParse = parse
	switch p.Dialect {
	case "", dialectClaude, dialectACP:
	default:
		return Profile{}, fmt.Errorf("profile: unknown dialect %q (want claude or acp)", p.Dialect)
	}
	switch {
	case p.Stdin != "" && p.Stdin != "text":
		return Profile{}, fmt.Errorf("profile: unknown stdin %q (want text or nothing)", p.Stdin)
	case p.Stdin != "" && p.Dialect != "":
		return Profile{}, fmt.Errorf("profile: dialect %q writes the CLI's stdin itself: stdin = %q must not be set", p.Dialect, p.Stdin)
	}
	for key := range p.ACPConfig {
		if key != "model" && key != "effort" {
			return Profile{}, fmt.Errorf("profile: acp_config key %q (want model or effort)", key)
		}
	}
	if (len(p.ACPSession) > 0 || len(p.ACPConfig) > 0) && p.Dialect != dialectACP {
		return Profile{}, fmt.Errorf("profile: acp_session and acp_config need dialect = \"acp\"")
	}
	switch p.Mode {
	case "":
	case "native":
		if p.Dialect == "" {
			return Profile{}, fmt.Errorf("profile: a native profile needs dialect = \"claude\" or \"acp\", which reads its tool calls")
		}
	default:
		return Profile{}, fmt.Errorf("profile: unknown mode %q (want native or nothing)", p.Mode)
	}
	if p.Dialect == dialectACP && !p.Live {
		return Profile{}, fmt.Errorf("profile: an acp CLI keeps one process for the session, so it is live")
	}
	for name := range p.Files {
		if !filepath.IsLocal(name) {
			return Profile{}, fmt.Errorf("profile: file %q must be a path inside the call's folder", name)
		}
	}
	for name, rel := range p.Private {
		if name == "" || !filepath.IsLocal(rel) {
			return Profile{}, fmt.Errorf("profile: private %q = %q must be a folder inside the call's folder", name, rel)
		}
	}
	for _, l := range p.Login {
		if l.File == "" || (len(l.From) == 0 && len(l.Keyring) == 0) || len(l.Keyring)%2 != 0 || !filepath.IsLocal(l.File) || !filepath.IsLocal(l.Into) {
			return Profile{}, fmt.Errorf("profile: login file %q needs from or keyring (attribute and value pairs), a local file and a local into", l.File)
		}
		if !p.inPrivate(l.Into) {
			return Profile{}, fmt.Errorf("profile: login file %q goes into %q, which is no private folder (a file of the person's must reach only a folder of the call's own)", l.File, l.Into)
		}
	}
	if !p.promptReachesTheCLI() {
		return Profile{}, fmt.Errorf("profile: the prompt reaches the CLI by no route (set dialect, stdin, or a file with {prompt})")
	}
	if len(p.Checks) == 0 && !p.Native() && p.ResidualRisk == "" {
		return Profile{}, fmt.Errorf("profile: no checks: the tools-off self-check would pass any lock")
	}
	if p.readers().parse == nil {
		return Profile{}, fmt.Errorf("profile: no reader for the stream of a CLI (dialect %q, exe %q): over acp it reads grok, agy and copilot, and with tools off only copilot and a contained agy", p.Dialect, p.Exe)
	}
	return p, nil
}

// fromBase is the profile whose fields are the base's, with each field that
// over's own text sets (md says which) replaced whole.
func fromBase(over Profile, md toml.MetaData) (Profile, error) {
	base, err := LoadProfile(over.Base)
	if err != nil {
		return Profile{}, err
	}
	if base.Base != "" {
		return Profile{}, fmt.Errorf("profile: base %q has a base of its own", over.Base)
	}
	bv, ov := reflect.ValueOf(&base).Elem(), reflect.ValueOf(over)
	for i := range bv.NumField() {
		if key := bv.Type().Field(i).Tag.Get("toml"); md.IsDefined(key) {
			bv.Field(i).Set(ov.Field(i))
		}
	}
	return base, nil
}

// Native reports whether the CLI runs its own tools (Mode).
func (p Profile) Native() bool { return p.Mode == "native" }

// Provider is the account the CLI signs in with: the profile's account, else
// its name.
func (p Profile) Provider(name string) string {
	if p.Account != "" {
		return p.Account
	}
	return name
}

// EffortsFor returns the effort words accepted by model, or the profile's
// default scale when the model has no override. An empty override means none.
func (p Profile) EffortsFor(model string) []string {
	if efforts, ok := p.ModelEfforts[model]; ok {
		return efforts
	}
	return p.Efforts
}

// EffortScale returns model's accepted effort words, or nil when the profile
// does not send an effort word.
func (p Profile) EffortScale(model string) []string {
	if !hasEffortHole(p.EffortArgv) {
		return nil
	}
	return p.EffortsFor(model)
}

func hasEffortHole(words []string) bool {
	for _, word := range words {
		if strings.Contains(word, "{effort}") {
			return true
		}
	}
	return false
}

// inPrivate reports whether rel is one of the profile's private folders or a
// folder inside one.
func (p Profile) inPrivate(rel string) bool {
	rel = filepath.Clean(rel)
	for _, dir := range p.Private {
		dir = filepath.Clean(dir)
		if rel == dir || strings.HasPrefix(rel, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// promptReachesTheCLI reports whether the prompt goes anywhere: on stdin, or
// into a file of the call folder. (It is never a word of the command line.)
func (p Profile) promptReachesTheCLI() bool {
	if p.Dialect != "" || p.Stdin != "" {
		return true
	}
	for _, text := range p.Files {
		if strings.Contains(text, "{prompt}") {
			return true
		}
	}
	return false
}

// retiredProfiles are the tools-off protocol profiles removed with issue #106,
// each with the native profile that replaces it. A name here is not mapped: the
// native brain has its tools on, which the person never chose for the old name.
var retiredProfiles = map[string]string{"claude": "claude-native", "grok": "grok-native"}

// RetiredHint is a sentence for an error about a brain, role pin or profile
// named name when name is a removed protocol arm, with what to write instead
// (docs/brains.md, "Removed: the claude and grok protocol arms"); "" otherwise.
func RetiredHint(name string) string {
	native, ok := retiredProfiles[name]
	if !ok {
		return ""
	}
	return fmt.Sprintf("%q, the arm that ran with its tools off, was removed: write %q, whose CLI runs its own tools, approved and shown by omabrain", name, native)
}

// LoadProfile returns a shipped profile by name, such as "claude-native".
func LoadProfile(name string) (Profile, error) {
	data, err := shipped.ReadFile("profiles/" + name + ".toml")
	if err != nil {
		if hint := RetiredHint(name); hint != "" {
			return Profile{}, fmt.Errorf("no shipped profile %q: %s", name, hint)
		}
		return Profile{}, fmt.Errorf("no shipped profile %q", name)
	}
	return ParseProfile(data)
}

// Command builds the command of one call: the profile's argv, its tool lock, its
// output words, then the model and the effort when they are given. exe fills
// the {exe} hole. The prompt is not on the command line; it goes on stdin.
func (p Profile) Command(exe, system, model, effort string) ([]string, error) {
	mapped, err := p.mapEffort(model, effort)
	if err != nil {
		return nil, err
	}
	words := append(append(append([]string{}, p.Argv...), p.ToolsOff...), p.Format...)
	if model != "" {
		words = append(words, p.ModelArgv...)
	}
	if mapped != "" {
		words = append(words, p.EffortArgv...)
	}
	holes := strings.NewReplacer("{exe}", exe, "{system}", p.escape(system), "{model}", model, "{effort}", mapped, "{agent}", agentName(system))
	argv := make([]string, len(words))
	for i, w := range words {
		argv[i] = holes.Replace(w)
		if len(argv[i]) > maxWord {
			return nil, fmt.Errorf("the system text is too long for one word of a command line")
		}
	}
	return argv, nil
}

// AgentArgs is the command words that tell the CLI of agent definitions: the
// AgentsArgv with {agents} filled by a JSON object of name to description and
// prompt. It is empty for no definitions, or a CLI that takes none. The object is
// the same text for the same definitions (keys sorted), so that a process
// started with them is kept for as long as they do not change.
func (p Profile) AgentArgs(defs []AgentDef) ([]string, error) {
	if len(defs) == 0 || len(p.AgentsArgv) == 0 {
		return nil, nil
	}
	object := make(map[string]AgentDef, len(defs))
	for _, d := range defs {
		d.Description = cmp.Or(d.Description, d.Name)
		object[d.Name] = d
	}
	data, err := json.Marshal(object)
	if err != nil {
		return nil, err
	}
	if len(data) > maxWord {
		return nil, fmt.Errorf("the agent definitions are too long for one word of a command line")
	}
	out := make([]string, len(p.AgentsArgv))
	for i, w := range p.AgentsArgv {
		out[i] = strings.ReplaceAll(w, "{agents}", string(data))
	}
	return out, nil
}

// mapEffort is the effort word the CLI takes for the model, nearest to the one asked.
func (p Profile) mapEffort(model, effort string) (string, error) {
	accepted := p.Efforts
	if only, ok := p.ModelEfforts[model]; ok {
		accepted = only
	}
	return MapEffort(accepted, effort)
}

// escape puts EscapeAt after every `@` that has none: it keeps the CLI from
// reading a mention, and reads as the path to the model. It does nothing
// for a profile with no EscapeAt.
func (p Profile) escape(s string) string {
	if p.EscapeAt == "" {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "@"+p.EscapeAt, "@"), "@", "@"+p.EscapeAt)
}

// unescape takes EscapeAt out of an answer.
func (p Profile) unescape(s string) string {
	if p.EscapeAt == "" {
		return s
	}
	return strings.ReplaceAll(s, p.EscapeAt, "")
}

// Prompt is the text the CLI is asked: the prefix, then the text with its
// mentions neutralized.
func (p Profile) Prompt(text string) string { return p.PromptPrefix + p.escape(text) }

// StdinText is what goes on the CLI's stdin for a prompt.
func (p Profile) StdinText(prompt string) (string, error) {
	switch {
	case p.Dialect == dialectClaude:
		return userLine(prompt)
	case p.Stdin == "text":
		return prompt, nil
	}
	return "", nil // the prompt is in a file, or the dialect writes its own requests (acp.go)
}

// FileTexts returns the files of the call's folder with their holes filled.
// The prompt is already escaped (Prompt); the system text is escaped here.
func (p Profile) FileTexts(system, prompt string) map[string]string {
	out := make(map[string]string, len(p.Files))
	holes := strings.NewReplacer("{system}", p.escape(system), "{prompt}", prompt)
	agent := strings.NewReplacer("{agent}", agentName(system))
	for name, tmpl := range p.Files {
		out[agent.Replace(name)] = holes.Replace(tmpl)
	}
	return out
}

// agentName is the name of the agent file for a system text, "brain-" and the
// start of its hash: a home that several processes share (a native brain's) holds
// one file for each text, so that a process never reads a file another is
// rewriting with a different text. It fills the {agent} hole of a command and of
// a file name.
func agentName(system string) string {
	sum := sha256.Sum256([]byte(system))
	return "brain-" + hex.EncodeToString(sum[:6])
}

// cleanEnvKeep are the names every call keeps: what a CLI needs to find its
// program, its home, its login and its cache, and nothing that holds a key. A
// profile adds its own with EnvPass. Everything else of ours stays out, so
// that `@/proc/self/environ` or a tool would read none of our keys.
var cleanEnvKeep = []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "TMPDIR", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR"}

// Environ returns the child's environment for the parent's (os.Environ form)
// and the call folder dir: the names of cleanEnvKeep and EnvPass, then Env,
// then Private as paths in dir. A name in Env or Private is not passed.
func (p Profile) Environ(parent []string, dir string) []string {
	keep := append(slices.Clone(cleanEnvKeep), p.EnvPass...)
	var env []string
	for _, kv := range parent {
		name, _, _ := strings.Cut(kv, "=")
		_, set := p.Env[name]
		_, priv := p.Private[name]
		if !set && !priv && slices.Contains(keep, name) {
			env = append(env, kv)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Env)) {
		env = append(env, name+"="+p.Env[name])
	}
	for _, name := range slices.Sorted(maps.Keys(p.Private)) {
		env = append(env, name+"="+filepath.Join(dir, p.Private[name]))
	}
	return env
}

// maxWord is the longest word a command line takes (Linux: 128 KB).
const maxWord = 131_000

// checkRevision is bumped when the self-check's own rules change (what it
// fails on), so that every cached verdict is made again.
const checkRevision = 4

// LockID is a hash of everything of the profile that sets the tool lock or
// the command line of the check that judges it: the words of the command line
// (including the ones the model and the effort add, and the efforts a call
// may ask for), the dialect that reads the stream, the files the CLI reads, the
// environment rules, the login files, the questions and the ceiling. A cached
// verdict holds for one LockID and one model (ToolCache). The catalog of
// models, the window and the vision flag are not the lock.
func (p Profile) LockID() string {
	data, _ := json.Marshal([]any{checkRevision, p.Exe, p.Dialect, p.Argv, p.ToolsOff, p.Format, p.ModelArgv, p.EffortArgv, p.Efforts, p.ModelEfforts,
		p.Stdin, p.ACPEvents, p.ACPSession, p.ACPConfig, p.GitIdentity, p.DenyTools, p.Files, p.PromptPrefix, p.EscapeAt, p.Env, p.EnvPass, p.Private, p.Login, p.Checks, p.CheckMaxInput}) // maps marshal sorted
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// ShippedProfiles returns the names of the shipped profiles, sorted.
func ShippedProfiles() []string {
	entries, _ := shipped.ReadDir("profiles")
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".toml"); ok {
			names = append(names, name)
		}
	}
	return names
}
