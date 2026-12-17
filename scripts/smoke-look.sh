#!/bin/sh
# The screen of `omabrain --demo` against goldens: what a person sees, colours
# and scrollback too, at 60 and 100 columns, with and without NO_COLOR
# (docs/terminal-look.md, "Demo mode"). It drives the built binary in a
# headless tmux server on its own socket. It is not part of check.sh.
#
#   scripts/smoke-look.sh            # compare with testdata/look/screen-*.golden
#   scripts/smoke-look.sh --update   # rewrite them
set -eu

# Run again under a timeout, so a hang cannot outlive the script.
if [ -z "${SMOKE_INNER:-}" ]; then
	set +e
	SMOKE_INNER=1 timeout 90 "$0" "$@"
	code=$?
	[ "$code" -eq 124 ] && echo "smoke-look: timed out after 90 s" >&2
	exit "$code"
fi

root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d /tmp/omabrain-look.XXXXXX)
S="tmux -L omabrain-look-$$ -f /dev/null"
update=0
[ "${1:-}" = --update ] && update=1
fail=0

cleanup() {
	$S kill-server 2>/dev/null || true
	rm -rf "$tmp" 2>/dev/null || { sleep 1; rm -rf "$tmp"; }
}
trap cleanup EXIT
trap 'exit 143' TERM INT

# No commit in the banner: it would change the goldens at every commit.
(cd "$root" && go build -buildvcs=false -o "$tmp/omabrain" ./cmd/omabrain)
mkdir -p "$tmp/home" "$tmp/scratch" "$root/testdata/look"

plain() { $S capture-pane -p -J -S - -t s | sed 's/ *$//'; }
# The screen and its scrollback with their colours, ESC written as \e. The
# times differ from run to run, and so does the scratch folder that the links
# of the demo's paths name (file://.../demo/greet.sh).
screen() {
	$S capture-pane -p -e -S - -t s |
		sed -E -e 's/\x1b/\\e/g' -e 's/ +$//' -e 's/· [0-9]+\.[0-9]s/· N.Ns/g' -e 's/· [0-9]+s ·/· Ns ·/g' \
			-e 's#file://[^\\]*/demo/#file://DEMO/#g' |
		sed -e :a -e '/^\n*$/{$d;N;ba' -e '}'
}

# wait_for DESCRIPTION CONDITION: poll for up to 15 s.
wait_for() {
	i=0
	while [ $i -lt 150 ]; do
		if eval "$2"; then return 0; fi
		sleep 0.1
		i=$((i + 1))
	done
	echo "FAIL: $1" >&2
	plain >&2
	exit 1
}

# The environment is made from nothing, so that the colours of ls, the locale
# and the like are the same on every run.
play() { # COLUMNS NAME [VAR=VALUE]
	$S new-session -d -s s -x "$1" -y 40 \
		"env -i PATH='$PATH' HOME=$tmp/home TMPDIR=$tmp/scratch LC_ALL=C.UTF-8 TERM=xterm-256color ${3:-} $tmp/omabrain --demo --demo-speed 0 2>/dev/null; sleep 60"
	wait_for "the demo of $2 ends" 'plain | grep -qF "git: 1 new commit" && plain | grep -q "^│ › *│$"'
	sleep 0.5
	golden=$root/testdata/look/screen-$2.golden
	screen >"$tmp/$2"
	if [ $update = 1 ]; then
		cp "$tmp/$2" "$golden"
		echo "updated: testdata/look/screen-$2.golden"
	elif diff -u "$golden" "$tmp/$2"; then
		echo "ok: $2"
	else
		echo "FAIL: $2" >&2
		fail=1
	fi
	$S send-keys -t s C-d
	wait_for "the demo of $2 removes its scratch home" '[ -z "$(ls -A "$tmp/scratch")" ]'
	$S kill-session -t s
}

for cols in 60 100; do
	play $cols $cols
	play $cols $cols-plain NO_COLOR=1
done

if [ "$fail" -ne 0 ]; then
	echo "smoke-look: FAILED (--update rewrites the goldens)" >&2
	exit 1
fi
echo "smoke-look: all screens match"
