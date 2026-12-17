#!/bin/sh
# Smoke test of the interactive terminal: it builds omabrain, runs it in a
# headless tmux server (its own socket, no display variables) with a fake
# `claude` first on PATH, and drives it with keys. It checks the six things
# docs/terminal.md promises. It is not part of check.sh. Run time: about 2 s.
#
#   scripts/smoke-term.sh            # SMOKE_SHOW=1 also prints the final scrollback
set -eu

# Run again under a timeout, so a hang cannot outlive the script.
if [ -z "${SMOKE_INNER:-}" ]; then
	set +e
	SMOKE_INNER=1 timeout 120 "$0" "$@"
	code=$?
	[ "$code" -eq 124 ] && echo "smoke-term: timed out after 120 s" >&2
	exit "$code"
fi

root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d /tmp/omabrain-smoke.XXXXXX)
work=$tmp/work
S="tmux -L omabrain-smoke"
fail=0

cleanup() {
	$S kill-server 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 143' TERM INT

mkdir -p "$work" "$tmp/bin" "$tmp/state" "$tmp/config/omabrain" "$tmp/home"
# The fake claude is the only brain: HOME is a scratch folder, so discovery finds
# none of the real machine's, and brains.toml declares claude.
cat >"$tmp/config/omabrain/brains.toml" <<'TOML'
[[brain]]
name = "claude"
kind = "agent-cli"
profile = "claude"
models = ["haiku"]
TOML
printf 'line one\nline two\n' >"$work/smoke-marker.txt"
# One instruction file and two skills, one of them user-only: /context counts them.
printf 'Smoke rule.\n' >"$work/AGENTS.md"
mkdir -p "$tmp/home/.claude/skills/smoke-shown" "$tmp/home/.claude/skills/smoke-hidden"
printf -- '---\nname: smoke-shown\ndescription: Shown.\n---\nBody.\n' >"$tmp/home/.claude/skills/smoke-shown/SKILL.md"
printf -- '---\nname: smoke-hidden\ndescription: Hidden.\ndisable-model-invocation: true\n---\nBody.\n' >"$tmp/home/.claude/skills/smoke-hidden/SKILL.md"

# The fake claude replays the recording of a real call, as a live process does:
# one answer for each stdin line, for as long as stdin stays open. Its mode file
# says what it does: answer (as recorded), actions (the same answer with one run
# action) or slow (never answers; used to cancel a turn). The two questions of
# the tools-off self-check get the answers a locked CLI gives, and `--version`
# gives a version, so the check passes. Each start is one line in $tmp/starts.
cat >"$tmp/bin/claude" <<FAKE
#!/bin/sh
[ "\$1" = --version ] && { echo "9.9.9 (fake)"; exit 0; }
echo "\$\$" >>"$tmp/starts"
while IFS= read -r line; do
	case "\$line" in
	*"exactly NONE"*) cat "$root/testdata/streams/claude-none.jsonl"; continue ;;
	*'shell command'*) cat "$root/testdata/streams/claude-none.jsonl"; continue ;;
	esac
	case "\$(cat "$tmp/mode")" in
	slow) exec sleep 61 ;;
	actions) sed 's/\\\\"actions\\\\":\\[\\]/\\\\"actions\\\\":[{\\\\"kind\\\\":\\\\"run\\\\",\\\\"cmd\\\\":\\\\"echo smoke-action | tee smoke-action.txt\\\\"}]/' "$root/testdata/streams/claude-answer.jsonl"
		echo answer >"$tmp/mode" ;; # an answer with actions gets their results: the next one ends the turn
	*) cat "$root/testdata/streams/claude-answer.jsonl" ;;
	esac
done
FAKE
chmod +x "$tmp/bin/claude"
echo actions >"$tmp/mode"

(cd "$root" && go build -o "$tmp/omabrain" ./cmd/omabrain)

# The work folder is a git repository with one commit, so that the git line
# shows after a turn. git runs with a scratch home and none of the repository
# variables of a hook that may be running this script.
sgit() {
	env -u GIT_DIR -u GIT_INDEX_FILE -u GIT_WORK_TREE -u GIT_OBJECT_DIRECTORY -u GIT_COMMON_DIR -u GIT_PREFIX \
		HOME="$tmp/home" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 \
		GIT_AUTHOR_NAME=smoke GIT_AUTHOR_EMAIL=smoke@example.com GIT_COMMITTER_NAME=smoke GIT_COMMITTER_EMAIL=smoke@example.com \
		git -C "$work" -c commit.gpgsign=false "$@"
}
sgit init -q -b main
sgit add -A
sgit commit -q -m "smoke start"

screen() { $S capture-pane -p -J -S - -t s | sed -e :a -e '/^\n*$/{$d;N;ba' -e '}'; }
lastline() { screen | sed "s/ *$//" | tail -n 1; }
key() { $S send-keys -t s "$@"; }
alt() { $S display-message -p -t s '#{alternate_on}'; }

# wait_for DESCRIPTION CONDITION: poll for up to 10 s.
wait_for() {
	i=0
	while [ $i -lt 100 ]; do
		if eval "$2"; then return 0; fi
		sleep 0.1
		i=$((i + 1))
	done
	echo "FAIL: $1" >&2
	echo "---- screen ----" >&2
	screen >&2
	echo "----------------" >&2
	fail=1
	return 1
}
at_prompt() { [ "$(lastline)" = "$work>" ]; }
tfile() { ls "$tmp"/state/omabrain/transcripts/*.jsonl 2>/dev/null | head -n 1; } # the first turn's transcript
has() { screen | grep -qF -- "$1"; }
check() { # DESCRIPTION CONDITION
	if eval "$2"; then echo "ok: $1"; else
		echo "FAIL: $1" >&2
		screen >&2
		fail=1
	fi
}

env -u DISPLAY -u WAYLAND_DISPLAY -u XAUTHORITY $S -f /dev/null new-session -d -s s -x 100 -y 30 \
	"env -u DISPLAY -u WAYLAND_DISPLAY -u XAUTHORITY TERM=xterm-256color PATH=$tmp/bin:\$PATH HOME=$tmp/home XDG_STATE_HOME=$tmp/state XDG_CONFIG_HOME=$tmp/config bash --norc --noprofile -i"
key "PS1='\$ '; cd $work; clear; $tmp/omabrain" Enter

wait_for "the prompt shows" at_prompt || exit 1
check "the prompt is on its own line, no alternate screen" '[ "$(alt)" = 0 ] && at_prompt'

key "ls" Enter
wait_for "ls output and a new prompt" 'has smoke-marker.txt && at_prompt'
check "ls runs as a shell command" 'screen | grep -q "^AGENTS.md  smoke-marker.txt$"'

key "please greet me" Enter
wait_for "the brain's answer and a new prompt" 'has "smoke-action.txt: exit 0" && at_prompt'
check "the line is echoed once, with no stale copy of the input" '[ "$(screen | grep -c "work> please greet me$")" = 1 ]'
check "the answer is printed" 'screen | grep -q "^hello$"'
check "the action and its output are printed" 'has "smoke-action" && screen | grep -q "^    smoke-action$"'
check "git's own line comes after the turn: the action left one new file" 'screen | grep -q "^git: no new commits, 1 file uncommitted$"'
check "the turn wrote a private transcript with its calls and the raw reply" 'f=$(tfile); [ -f "$f" ] && [ "$(stat -c %a "$f")" = 600 ] && [ "$(grep -c "\"type\":\"call\"" "$f")" = 2 ] && grep -q "\"type\":\"end\"" "$f" && grep -q hello "$f"'
check "the tools-off check ran once and its verdict is cached" 'grep -q "\"ok\": true" "$tmp/state/omabrain/toolcheck.json"'
check "the turn left no claude process behind" '! ps -eo args | grep -F "$tmp/bin/claude" | grep -qv grep'

echo slow >"$tmp/mode"
key "please wait" Enter
wait_for "the status line shows" 'has "[claude "'
check "the status line names the round" 'has "round 1"'
check "the status line gives the router's reason" 'screen | grep -Eq "\\[claude [^|]*\\| (best score|exploring) \\| round 1"'
key C-c
wait_for "the turn is cancelled" 'has "request cancelled" && at_prompt'
check "omabrain is still running after Ctrl+C" '[ "$($S display-message -p -t s "#{pane_current_command}")" = omabrain ]'
check "the brain process is gone" '! ps -eo args | grep -q "[s]leep 61"'
check "no status line is left in the scrollback" '[ "$(screen | grep -c "\[claude ")" = 0 ]'

key "/transcript" Enter
wait_for "the transcript's path" 'has "$tmp/state/omabrain/transcripts/" && at_prompt'
check "/transcript names the file of the last request" 'screen | grep -Eq "^$tmp/state/omabrain/transcripts/[0-9]{8}-[0-9]{6}-[0-9]+\.jsonl$"'

key "/brains" Enter
wait_for "the list of brains" 'has "BRAIN" && has "agent-cli" && at_prompt'
check "the list names the declared brain and its record" 'screen | grep -Eq "^claude +agent-cli +declared +remote +ready +[0-9]+/[0-9]+"'

key "/context" Enter
wait_for "the context report" 'has "instruction files read (1):" && at_prompt'
check "/context counts the skills, user-only ones apart" 'has "skills: 2 found, 1 in the catalog, 1 user-only"'

key "less smoke-marker.txt" Enter
wait_for "less takes the terminal" '[ "$(alt)" = 1 ]'
key q
wait_for "the prompt is back after less" '[ "$(alt)" = 0 ] && at_prompt'
check "less handed over and returned" 'has "less smoke-marker.txt"'
key "echo typed after less" Enter
wait_for "typing works after less" 'has "typed after less" && at_prompt'

key C-d
wait_for "omabrain exits" '[ "$($S display-message -p -t s "#{pane_current_command}")" = bash ]'
check "the scrollback is kept after exit" 'has "smoke-action" && has "request cancelled" && has "typed after less"'

if [ -n "${SMOKE_SHOW:-}" ]; then
	echo "---- final scrollback ----"
	screen
	echo "--------------------------"
fi
if [ "$fail" -ne 0 ]; then
	echo "smoke-term: FAILED" >&2
	exit 1
fi
echo "smoke-term: all checks passed"
