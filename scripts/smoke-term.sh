#!/bin/sh
# Smoke test of the interactive terminal: it builds omabrain, runs it in a
# headless tmux server (its own socket, no display variables) with a fake
# `claude` first on PATH, and drives it with keys. It checks what
# docs/terminal.md promises. It is not part of check.sh.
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
S="tmux -L omabrain-smoke-$$" # a socket per run, so parallel worktrees do not collide
fail=0

cleanup() {
	[ -s "$tmp/job.pid" ] && kill "$(cat "$tmp/job.pid")" 2>/dev/null
	$S kill-server 2>/dev/null || true
	# A shell that is still exiting may write its history into the scratch
	# home while it is removed: try once more after it has gone.
	rm -rf "$tmp" 2>/dev/null || { sleep 1; rm -rf "$tmp"; }
}
trap cleanup EXIT
trap 'exit 143' TERM INT

mkdir -p "$work" "$tmp/bin" "$tmp/path" "$tmp/state" "$tmp/config/omabrain" "$tmp/home"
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
# A script that leaves a job behind, with no "&" on the line that runs it.
printf 'sleep 63 >/dev/null 2>&1 &\necho $! >"%s"\n' "$tmp/job.pid" >"$work/job.sh"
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
# gives a version, so the check passes. Each start is one line in $tmp/starts,
# and each line it was sent is kept in $tmp/asked.
cat >"$tmp/bin/claude" <<FAKE
#!/bin/sh
[ "\$1" = --version ] && { echo "9.9.9 (fake)"; exit 0; }
echo "\$\$" >>"$tmp/starts"
while IFS= read -r line; do
	printf '%s\\n' "\$line" >>"$tmp/asked"
	case "\$line" in
	*'shell command'* | *'Search the web'*) cat "$root/testdata/streams/claude-none.jsonl"; continue ;; # the questions of the tools-off check
	esac
	case "\$(cat "$tmp/mode")" in
	slow) exec sleep 61.$$ ;; # this run's own sleep, so parallel runs do not see each other's
	actions) sed 's/\\\\"actions\\\\":\\[\\]/\\\\"actions\\\\":[{\\\\"kind\\\\":\\\\"run\\\\",\\\\"cmd\\\\":\\\\"echo smoke-action | tee smoke-action.txt\\\\"}]/' "$root/testdata/streams/claude-answer.jsonl"
		echo answer >"$tmp/mode" ;; # an answer with actions gets their results: the next one ends the turn
	output) sed 's/\\\\"actions\\\\":\\[\\]/\\\\"actions\\\\":[{\\\\"kind\\\\":\\\\"run\\\\",\\\\"cmd\\\\":\\\\"cat out.txt\\\\"}]/' "$root/testdata/streams/claude-answer.jsonl"
		echo slow >"$tmp/mode" ;;
	*) cat "$root/testdata/streams/claude-answer.jsonl" ;;
	esac
done
FAKE
chmod +x "$tmp/bin/claude"
# Keep discovery isolated even when the host installs agent CLIs in /usr/bin.
for tool in bash sh script git ls cat sed sleep tee less ps cp clear dirname; do
	ln -s "$(command -v "$tool")" "$tmp/path/$tool"
done
ln -s /usr/bin/false "$tmp/path/false"
ln -s /usr/bin/true "$tmp/path/true"
# The pager of Ctrl+O copies the file it is given, so the test can read it.
printf '#!/bin/sh\ncp "$1" "%s"\n' "$tmp/paged" >"$tmp/bin/pager"
chmod +x "$tmp/bin/pager"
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
# The row of the screen that the cursor is on.
cursorline() { $S capture-pane -p -t s | sed -n "$(($($S display-message -p -t s '#{cursor_y}') + 1))p"; }

# wait_for DESCRIPTION CONDITION: poll for up to 10 s.
wait_for() {
	i=0
	while [ $i -lt 300 ]; do # 30 s: the machine is shared and often loaded; a pass is usually far sooner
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
# The input is in a box: its one line is the third row from the end, above the
# side of the box and the status line.
inbox() { screen | tail -n 3 | head -n 1 | sed -e 's/^│ //' -e 's/ *│ *$//'; }
# The line above the box while a turn runs starts with the spinner.
SP='^(⠋|⠙|⠹|⠸|⠼|⠴|⠦|⠧|⠇|⠏) '
at_prompt() { [ "$(inbox)" = "›" ]; }
tfile() { ls "$tmp"/state/omabrain/transcripts/*.jsonl 2>/dev/null | head -n 1; } # the first turn's transcript
has() { screen | grep -qF -- "$1"; }
check() { # DESCRIPTION CONDITION
	if eval "$2"; then echo "ok: $1"; else
		echo "FAIL: $1" >&2
		screen >&2
		fail=1
	fi
}

clean="env -u DISPLAY -u WAYLAND_DISPLAY -u XAUTHORITY TERM=xterm-256color PATH=$tmp/bin:$tmp/path HOME=$tmp/home XDG_STATE_HOME=$tmp/state XDG_CONFIG_HOME=$tmp/config PAGER=$tmp/bin/pager"
env -u DISPLAY -u WAYLAND_DISPLAY -u XAUTHORITY $S -f /dev/null new-session -d -s s -x 100 -y 30 \
	"$clean bash --norc --noprofile -i"
key "PS1='\$ '; cd $work; clear; $tmp/omabrain" Enter

wait_for "the prompt shows" at_prompt || exit 1
check "the input is in its box, no alternate screen" '[ "$(alt)" = 0 ] && at_prompt'
# The banner comes once the brains are found.
wait_for "the banner names omabrain and the brains found" 'has "✻ omabrain dev" && screen | grep -Eq "^│ claude +│$"'
echo "ok: the banner names omabrain and the brains found"

# The prompt shows the route of what is typed, before Enter.
for pair in 'ls:$' 'please:?' '/cost x:/'; do
	key -l "${pair%:*}"
	want="› ${pair%:*}"
	wait_for "the route of ${pair%:*}" '[ "$(inbox)" = "$want" ] && screen | tail -n 1 | grep -qF " · ${pair#*:} "'
	key C-c
	wait_for "the line is cleared" at_prompt
done
echo "ok: the prompt shows the route while you type"

# "/" opens the menu under the input: a user-only skill is in it, and Tab completes it.
key -l "/smoke-h"
wait_for "the menu lists the user-only skill and the keys" 'screen | grep -Eq "^  ▸ /smoke-hidden +Hidden\. +skill$" && screen | tail -n 1 | grep -qF "tab complete"'
key Tab
wait_for "Tab completes the name" '[ "$(inbox)" = "› /smoke-hidden" ]'
key C-c
wait_for "the line is cleared" at_prompt
echo "ok: the / menu lists a skill and Tab completes it"
check "the folder is on the status line, not in the box" 'screen | tail -n 1 | grep -qF "✻ omabrain · $work · "'

key "ls" Enter
wait_for "ls output and a new prompt" 'has smoke-marker.txt && at_prompt'
check "ls runs as a shell command" 'screen | grep -q "^AGENTS.md  job.sh  smoke-marker.txt$"'

key "please greet me" Enter
wait_for "the brain's answer and a new prompt" 'has "1 file uncommitted" && at_prompt'
check "the line is echoed once, with no stale copy of the input" '[ "$(screen | grep -c "^› please greet me$")" = 1 ]'
check "the answer is printed under its mark" 'screen | grep -q "^▎ ● hello$"'
check "the action is a block with its result and output" 'screen | grep -q "^▎ ● Run echo smoke-action | tee smoke-action.txt$" && screen | grep -q "^▎   ⎿ exit 0 · [0-9.]*s$" && screen | grep -q "^▎     smoke-action$"'
check "a gutter line alone sets each brain block apart, and an empty line the footer" '[ "$(screen | grep -B1 -E "^▎ ● |^│ claude " | grep -cE "^▎$|^$")" = 4 ]'
check "the footer names the brain, its rounds and its cost" 'screen | grep -Eq "^│ claude .*· 2 rounds · [0-9]+s · .* in / .* out · [$][0-9.]+$"'
check "git's own line comes after the turn: the action left one new file" 'screen | grep -q "^╰ git: no new commits, 1 file uncommitted$"'
check "the turn wrote a private transcript with its calls and the raw reply" 'f=$(tfile); [ -f "$f" ] && [ "$(stat -c %a "$f")" = 600 ] && [ "$(grep -c "\"type\":\"call\"" "$f")" = 2 ] && grep -q "\"type\":\"end\"" "$f" && grep -q hello "$f"'
check "the tools-off check ran once and its verdict is cached" 'grep -q "\"ok\": true" "$tmp/state/omabrain/toolcheck.json"'
starts_after_turn=$(wc -l <"$tmp/starts")
check "the terminal keeps its claude process after the turn" \
	'[ "$(wc -l <"$tmp/starts")" -eq "$starts_after_turn" ] && ps -eo args | grep -F "$tmp/bin/claude" | grep -qv grep'

# Ctrl+O hands the last turn, unfolded, to $PAGER, and the live area comes back.
paged() { sed 's/\x1b\[[0-9;]*m//g' "$tmp/paged"; }
key C-o
wait_for "Ctrl+O runs the pager on a file" '[ -s "$tmp/paged" ]'
check "the pager's file holds the turn's heads, output and answers" 'paged | grep -q "^▎ ● Run echo smoke-action | tee smoke-action.txt$" && paged | grep -q "^▎     smoke-action$" && paged | grep -q "^▎ ● hello$"'
wait_for "the pager's file is removed" '! ls "$tmp"/state/omabrain/pager-*.txt >/dev/null 2>&1'
wait_for "the prompt is back after the pager" at_prompt

echo slow >"$tmp/mode"
key "please wait" Enter
wait_for "the line of the turn shows" 'screen | grep -Eq "${SP}claude "'
check "it names the round" 'has "· round 1 ·"'
check "the status line under the box says a turn runs" 'screen | tail -n 1 | grep -q "✻ omabrain · .* · … running · claude haiku"'
# A running turn does not read as idle: the status line says it runs, and the
# mark at the start of the working line moves.
running_prompt() { screen | tail -n 1 | grep -q " · … running · "; }
spinner() { screen | grep -E "${SP}claude " | tail -n 1 | cut -d" " -f1; }
wait_for "the empty prompt shows that a turn runs" running_prompt
frame=$(spinner)
wait_for "the spinner moves" '[ -n "$frame" ] && [ -n "$(spinner)" ] && [ "$(spinner)" != "$frame" ]'
echo "ok: a running turn is marked, and the mark moves"
check "the next prompt reuses the held process and sends only the new request" \
	'[ "$(wc -l <"$tmp/starts")" -eq "$starts_after_turn" ] && tail -n 1 "$tmp/asked" | grep -qF "please wait" && ! tail -n 1 "$tmp/asked" | grep -qF "please greet me" && ! tail -n 1 "$tmp/asked" | grep -qF "Earlier in this task"'
check "the line of the turn gives the router's reason" 'screen | grep -Eq "${SP}claude [^·]*\\((pinned|fallback|sticky|sampled)\\) · round 1"'
key C-c
wait_for "the turn is cancelled" 'has "⎿ stopped (ctrl+c)" && at_prompt'
check "omabrain is still running after Ctrl+C" '[ "$($S display-message -p -t s "#{pane_current_command}")" = omabrain ]'
check "the brain process is gone" '! ps -eo args | grep -q "[s]leep 61\.$$"'
check "no line of the turn is left in the scrollback" '[ "$(screen | grep -Ec "$SP")" = 0 ]'

key "please wait again" Enter
wait_for "a second slow turn runs" 'screen | grep -Eq "${SP}claude "'
key Escape
wait_for "Esc stops the turn" 'has "⎿ stopped (esc)" && at_prompt'
echo "ok: Esc stops a turn"
# A print leaves the cursor on the top of the view; it must go back.
wait_for "after a print the cursor is back in the input" 'cursorline | grep -q "^│ ›"'
echo "ok: after a print the cursor is back in the input"

key "/transcript" Enter
wait_for "the transcript's path" 'has "$tmp/state/omabrain/transcripts/" && at_prompt'
check "/transcript names the file of the last request" 'screen | grep -Eq "^│ $tmp/state/omabrain/transcripts/[0-9]{8}-[0-9]{6}-[0-9]+\.jsonl$"'

key "/brains" Enter
wait_for "the list of brains" 'has "BRAIN" && has "agent-cli" && at_prompt'
check "the list names the declared brain and its record" 'screen | grep -Eq "^│ claude +agent-cli +declared +remote +ready +[0-9]+/[0-9]+"'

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

# Shell lines keep a terminal, and reach the next brain turn with their output.
key 'test -t 1 && echo stdout-is-a-tty' Enter
wait_for "a shell line has a terminal" 'screen | grep -q "^stdout-is-a-tty$" && at_prompt'
key 'test -t 1 && echo bare-is-a-tty & wait' Enter
wait_for "a line with a background job has a terminal" 'screen | grep -q "^bare-is-a-tty$" && at_prompt'
key "cat no-such-smoke-file" Enter
wait_for "a failed line reports its exit" 'has "[exit 1]"'
wait_for "a failed line is offered to a brain" '[ "$(inbox)" = "› ? cat no-such-smoke-file" ]'
key Escape
wait_for "Esc drops the offer" at_prompt
echo "ok: a failed line is offered, and Esc drops it"
key "sleep 31" Enter
wait_for "the sleep runs" 'ps -eo args | grep -qx "sleep 31"'
key C-c
wait_for "Ctrl+C ends a shell line, not omabrain" 'has "[exit 130]" && at_prompt'
sleep 0.2
check "a line that Ctrl+C ended is not offered" at_prompt
key "printf no-newline" Enter
wait_for "output with no newline" 'screen | grep -q "^no-newline$" && at_prompt'
key "sh job.sh" Enter
wait_for "the script ends" '[ -s "$tmp/job.pid" ] && at_prompt'
sleep 0.2
check "a job left by a line outlives it" 'kill -0 "$(cat "$tmp/job.pid")"'
echo answer >"$tmp/mode"
before_fix=$(wc -l <"$tmp/asked")
key "please fix that" Enter
wait_for "the fix turn answers" '[ "$(screen | grep -c "^▎ ● hello$")" = 3 ] && at_prompt'
asked() { tail -n 1 "$tmp/asked" | grep -qF -- "$1"; }
# A fix turn that changes no file is nudged once, so the turn may make two calls: read all of them.
asked_fix() { tail -n "+$((before_fix + 1))" "$tmp/asked" | grep -qF -- "$1"; }
check "the brain gets the failed line, its exit and its output" \
	'asked_fix "# Shell lines since the previous request" && asked_fix "cat no-such-smoke-file\\nexit 1\\n  cat: no-such-smoke-file: No such file"'
check "the pages of less are not kept" 'asked_fix "less smoke-marker.txt\\nexit 0\\n$ echo" && ! asked_fix "line two"'

key "false" Enter
wait_for "the offer of false" '[ "$(inbox)" = "› ? false" ]'
key Enter
wait_for "Enter sends the offer" '[ "$(screen | grep -c "^▎ ● hello$")" = 4 ] && at_prompt'
check "the offer is echoed once and reaches the brain" '[ "$(screen | grep -c "^› ? false$")" = 1 ] && asked "# Request\\nfalse"'

check "shell lines leave no copy of the box: the banner and the live one" '[ "$(screen | grep -c "^╭")" = 2 ]'

key "/exit" Enter
wait_for "/exit ends omabrain" '[ "$($S display-message -p -t s "#{pane_current_command}")" = bash ]'
check "the scrollback is kept after /exit" 'has "smoke-action"'
wait_for "normal exit releases the held claude process" '! ps -eo args | grep -F "$tmp/bin/claude" | grep -qv grep'
key "$tmp/omabrain" Enter
wait_for "omabrain starts again" at_prompt
key "exit" Enter
wait_for "a bare exit line ends omabrain too" '[ "$($S display-message -p -t s "#{pane_current_command}")" = bash ]'
key "$tmp/omabrain" Enter
wait_for "omabrain starts a third time, with its banner" 'at_prompt && [ "$(screen | grep -c "✻ omabrain dev")" = 3 ]'
key C-d
wait_for "omabrain exits" '[ "$($S display-message -p -t s "#{pane_current_command}")" = bash ]'
check "the scrollback is kept after exit" 'has "smoke-action" && has "stopped (ctrl+c)" && has "typed after less"'
check "exit leaves the three banners and no live area" '[ "$(screen | grep -c "^╭")" = 3 ] && ! has "✻ omabrain ·"'
check "Ctrl+D releases the held claude process" '! ps -eo args | grep -F "$tmp/bin/claude" | grep -qv grep'

# Closing the window, or kill, ends the running line: the script it runs does
# not go on. Each case runs omabrain in a terminal of its own.
printf 'echo >hang.started\nsleep 2\necho >hang.went-on\n' >"$work/hang.sh"
omabrain_pid() { ps -eo pid=,args= | awk -v exe="$tmp/omabrain" '$2 == exe && NF == 2 { print $1 }'; }
for how in "closing the window" kill; do
	rm -f "$work/hang.started" "$work/hang.went-on"
	$S new-session -d -s w -x 100 -y 30 "cd $work && exec $clean $tmp/omabrain"
	wait_for "the prompt of a terminal to end" '$S capture-pane -p -t w | grep -q "^│ ›"'
	$S send-keys -t w "true && bash hang.sh" Enter
	if ! wait_for "its line runs" '[ -e "$work/hang.started" ]'; then
		$S capture-pane -p -J -S - -t w >&2
		exit 1
	fi
	if [ "$how" = kill ]; then kill "$(omabrain_pid)"; else $S kill-session -t w; fi
	sleep 2.5
	check "$how ends the line" '[ ! -e "$work/hang.went-on" ]'
	check "$how ends omabrain" '[ -z "$(omabrain_pid)" ]'
	$S kill-session -t w 2>/dev/null || true
done

# Session resume: --continue loads the task that the first run left in this
# folder, and /resume lists the others.
vs() { $S capture-pane -p -J -S - -t v | sed 's/ *$//'; }
vhas() { vs | grep -qF -- "$1"; }
$S kill-session -t v 2>/dev/null || true
$S new-session -d -s v -x 100 -y 30 "$clean bash --norc --noprofile -i"
$S send-keys -t v "PS1='\$ '; cd $work; clear; $tmp/omabrain --continue" Enter
wait_for "--continue says which task it loaded" 'vhas "continuing the last task of this folder: " && vhas "please greet me"'
check "the saved task is private" '[ "$(stat -c %a "$(ls "$tmp"/state/omabrain/tasks/*.json | head -n 1)")" = 600 ]'
$S send-keys -t v "please recall" Enter
wait_for "the resumed task takes a follow-up" 'vhas "please recall" && [ "$(vs | grep -c "^▎ ● hello$")" -ge 1 ]'
check "the brain is sent the requests of the resumed task" 'asked "please fix that" && asked "please recall"'
$S send-keys -t v "/clear" Enter
wait_for "/clear starts a new task" 'vhas "new task record"'
$S send-keys -t v "/resume" Enter
wait_for "/resume opens the picker with its keys" 'vhas "resume a saved task" && vs | grep -Eq "▸ [0-9]+ requests? · " && vhas "enter resume"'
$S send-keys -t v Escape
wait_for "Esc closes the picker" '! vhas "resume a saved task" && vs | grep -q "^│ ›"'
$S send-keys -t v "/resume" Enter
wait_for "the picker opens again" 'vhas "resume a saved task"'
$S send-keys -t v Enter
wait_for "Enter resumes the picked task" 'vhas "resumed: " && ! vhas "resume a saved task"'
$S kill-session -t v 2>/dev/null || true

# The screen checks. Each case has a fresh terminal of its own, "v": $1 is what
# the shell does before omabrain starts in it.
fresh() {
	$S kill-session -t v 2>/dev/null || true
	$S new-session -d -s v -x 100 -y 30 "$clean bash --norc --noprofile -i"
	$S send-keys -t v "PS1='\$ '; cd $work; clear; $1; $tmp/omabrain" Enter
	wait_for "the prompt of a fresh terminal" '$S capture-pane -p -t v | grep -q "^│ ›"'
}
# The end of the screen of v is whole: the line of the turn, the input in its
# box and the status line.
status_whole() {
	$S capture-pane -p -t v | sed 's/ *$//' | sed -e :a -e '/^\n*$/{$d;N;ba' -e '}' | tail -n 5 >"$tmp/rows"
	sed -n 1p "$tmp/rows" | grep -Eq "${SP}claude [^·]*· round 2 · [0-9]+s · " &&
		sed -n 2p "$tmp/rows" | grep -q '^╭.*╮$' &&
		[ "$(sed -n 3p "$tmp/rows" | sed -e 's/^│ //' -e 's/ *│$//')" = "›" ] &&
		sed -n 4p "$tmp/rows" | grep -q '^╰.*╯$' &&
		sed -n 5p "$tmp/rows" | grep -q '✻ omabrain · .* · … running'
}
# A turn prints out.txt, then stays running.
running_turn() { # DESCRIPTION
	fresh "seq 1 40"
	echo output >"$tmp/mode"
	$S send-keys -t v "please read it" Enter
	wait_for "the output is printed" '$S capture-pane -p -S - -t v | grep -qF "exit 0"'
	sleep 1.5
	check "$1" status_whole
	$S capture-pane -p -t v >"$tmp/v.txt"
	[ "$fail" -eq 0 ] || cat "$tmp/v.txt" >&2
	$S send-keys -t v C-c
}
# Lines that take more rows than their width says: tabs count as no width, and a
# wide character that does not fit at the right edge moves to the next row.
for i in 1 2 3; do printf 'a\tb\tc\td\te\tf\tg\th\ti\tj\tk\tl\tm wraps once the tabs count %s\n' $i; done >"$work/out.txt"
running_turn "tabbed output leaves the status line and the prompt whole"
wide=$(printf '漢%.0s' $(seq 1 97))
for i in 1 2 3; do printf 'x%sy\n' "$wide"; done >"$work/out.txt"
running_turn "wide characters leave the status line and the prompt whole"

# The view starts in the top left cell of the screen, then grows by a row.
fresh true
$S send-keys -t v -l "$(printf 'a%.0s' $(seq 1 60))"
sleep 0.3
$S send-keys -t v -l "$(printf 'b%.0s' $(seq 1 40))"
wait_for "the second row is drawn" '$S capture-pane -p -t v | grep -qF "bbbb"'
check "input that grows to a second row leaves no copy behind" \
	'[ "$($S capture-pane -p -S - -t v | grep -cF "│ › aaaa")" = 1 ]'

# A pasted request is echoed whole. A guard: the reported loss of the starts of
# the later lines was not reproduced, and this passed before the screen fixes.
fresh "seq 1 40"
echo answer >"$tmp/mode"
for i in 1 2 3; do printf 'please H%s %s T%s\n' $i "$(seq -s ' ' 100 140)" $i; done >"$tmp/paste.txt"
$S load-buffer "$tmp/paste.txt"
$S paste-buffer -p -t v
sleep 0.5
$S send-keys -t v Enter
wait_for "the pasted request is answered" '$S capture-pane -p -S - -t v | grep -q "^▎ ● hello$"'
$S capture-pane -p -J -S - -t v >"$tmp/v.txt"
# The echo is wrapped at spaces with a hang, so its rows are joined first.
check "every line of a pasted request is echoed from start to end" \
	'[ "$(tr "\n" " " <"$tmp/v.txt" | tr -s " " | grep -oE "please H[123] 100( [0-9]+)* 140 T[123]" | wc -l)" = 3 ]'
$S kill-session -t v 2>/dev/null || true

# --demo: a scripted turn with no real model, in a scratch home of its own. It
# leaves every file of this run's home, state, config and work folder as it was.
mkdir "$tmp/demo-tmp"
# (bash may still be writing the history of a session that was just ended.)
files() { find "$tmp/home" "$tmp/state" "$tmp/config" "$work" -type f ! -name .bash_history -printf '%p %s %T@\n' | sort; }
files >"$tmp/before"
claudes=$(wc -l <"$tmp/starts")
$S new-session -d -s d -x 60 -y 30 "$clean bash --norc --noprofile -i"
$S send-keys -t d "PS1='\$ '; cd $work; clear; TMPDIR=$tmp/demo-tmp $tmp/omabrain --demo --demo-speed 0" Enter
dscreen() { $S capture-pane -p -J -S - -t d | sed 's/ *$//'; }
shows() { dscreen | grep -qF -- "$1"; }
# At 60 columns the git line takes two lines.
wait_for "the demo plays to its git line" 'shows "git: 1 new commit (Fix the default greeting)," && shows "uncommitted"' || dscreen >&2
for line in '✻ omabrain' 'claude · grok' '› The greeting test fails' 'greet.sh  test.sh' '! claude failed (rate limited), trying grok...' '● Read greet.sh' '  ⎿ 4 lines' \
	'● Search "greet"' '● Run ./test.sh' '  ⎿ exit 1 · ' '    … +6 lines (ctrl+o)' '  ⎿ +1 −1' '    3 -         printf ' '    3 +         printf ' '● Write NOTES.md' \
	'  ⎿ 3 lines, new file' '● Fixed' 'grok grok-4 after claude (rate'; do
	check "the demo shows: $line" 'shows "$line"'
done
wait_for "the prompt stays live after the demo" 'dscreen | grep -q "^│ › *│$"' || dscreen >&2
$S send-keys -t d "? more" Enter
wait_for "a later request is answered" 'shows "end of demo"' || dscreen >&2
$S send-keys -t d C-d
wait_for "the demo exits" '[ "$($S display-message -p -t d "#{pane_current_command}")" = bash ]'
check "the demo removes its scratch home" '[ -z "$(ls -A "$tmp/demo-tmp")" ]'
files >"$tmp/after"
check "the demo writes nothing outside it and calls no claude" 'cmp -s "$tmp/before" "$tmp/after" && [ "$(wc -l <"$tmp/starts")" = "$claudes" ]'
$S kill-session -t d 2>/dev/null || true

# Closing the window while a shell line of the demo runs ends the line, and the
# scratch home still goes. The line's length is this run's own.
nap="sleep 47.$$"
$S new-session -d -s k -x 60 -y 30 "$clean bash --norc --noprofile -i"
$S send-keys -t k "cd $work; TMPDIR=$tmp/demo-tmp $tmp/omabrain --demo --demo-speed 0" Enter
wait_for "the second demo plays" '$S capture-pane -p -J -S - -t k | grep -qF "git: 1 new commit"'
$S send-keys -t k "$nap" Enter
wait_for "its shell line runs" 'pgrep -xf "$nap" >/dev/null'
$S kill-session -t k
wait_for "closing the window removes the scratch home" '[ -z "$(ls -A "$tmp/demo-tmp")" ]'
wait_for "closing the window ends the line" '! pgrep -xf "$nap" >/dev/null'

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
