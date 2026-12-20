#!/bin/bash
# Drag a herdr pane border back and forth under a live omabrain and count the
# stray border rows the redraw leaves (issue #96). tmux cannot show this: it
# updates the pty size lazily. herdr's terminal is Ghostty's, and it resizes
# in small steps like a real window drag.
#
#   scripts/herdr-resize.sh [omabrain-binary] [trials]
#
# Needs herdr-app and hc (run inside the owner's herdr window; it opens and
# closes its own tab), magick, python3. It uses a scratch state folder.
# KEEP=/path/prefix saves each trial's screenshot as prefix.N.png.
# Prints one count per trial: the stray horizontal rules just above the input
# box, 0 when clean (99: no box found). Exit 1 if any trial shows more.
# A first launch prints the banner and notices, whose full-width rules wrap
# like any history, so the state folder is warmed by one launch first and the
# trials start from a bare prompt.
set -u
BIN=${1:-omabrain}; TRIALS=${2:-3}
BIN=$(command -v "$BIN") || { echo "no such binary: $1" >&2; exit 2; }
S=$(mktemp -d); trap 'rm -rf "$S"' EXIT
bad=0
W=$(herdr-app do tab.new --name resize-warm --argv "[\"env\",\"XDG_STATE_HOME=$S/state\",\"$BIN\"]" | python3 -c "import sys,json;print(json.load(sys.stdin)['tab'])")
sleep 10; herdr-app do tab.close --id "$W" >/dev/null
for n in $(seq "$TRIALS"); do
  R=$(herdr-app do tab.new --name resize-check --argv "[\"env\",\"XDG_STATE_HOME=$S/state\",\"$BIN\"]")
  T=$(echo "$R" | python3 -c "import sys,json;print(json.load(sys.stdin)['terminal'])")
  TAB=$(echo "$R" | python3 -c "import sys,json;print(json.load(sys.stdin)['tab'])")
  sleep 4
  P=$(herdr-app ls | python3 -c "
import sys,json
def walk(o):
    if isinstance(o,dict):
        if o.get('terminal')=='$T' and 'pane' in o: return o['pane']
        for v in o.values():
            r=walk(v)
            if r: return r
    elif isinstance(o,list):
        for v in o:
            r=walk(v)
            if r: return r
print(walk(json.load(sys.stdin)))")
  herdr-app do pane.split --pane "$P" --direction right --argv '["sleep","900"]' >/dev/null; sleep 1.5
  for round in 1 2 3; do
    for i in $(seq 40); do herdr-app do pane.resize --pane "$P" --direction left --px 6 >/dev/null; done
    for i in $(seq 40); do herdr-app do pane.resize --pane "$P" --direction right --px 6 >/dev/null; done
  done
  sleep 1.5
  herdr-app shot "$S/shot.png" >/dev/null
  [ -n "${KEEP:-}" ] && cp "$S/shot.png" "$KEEP.$n.png"
  herdr-app do tab.close --id "$TAB" >/dev/null
  count=$(python3 - "$S/shot.png" <<'PY'
import subprocess, sys
# Horizontal rules of the left pane (at the default window layout). The input
# box is the last two: its bottom, and its top 36 px above. A stray border is a
# rule within three rows above the box's top. The banner's rules are not
# counted: a window narrower than the history it holds wraps that, whatever
# the redraw does.
x, y, w, h = 275, 90, 560, 660
raw = subprocess.run(["magick", sys.argv[1], "-crop", f"{w}x{h}+{x}+{y}", "+repage",
                      "-colorspace", "Gray", "-depth", "8", "gray:-"], capture_output=True).stdout
bg = sorted(raw)[len(raw) // 2]
rules, prev = [], False
for i in range(h):
    best = cur = 0
    for p in raw[i * w:(i + 1) * w]:
        cur = cur + 1 if abs(p - bg) > 25 else 0
        best = max(best, cur)
    hit = best > 120
    if hit and not prev:
        rules.append(i)
    prev = hit
bottom = rules[-1] if rules else -1
tops = [r for r in rules if abs(r - (bottom - 36)) <= 6]
if bottom < 0 or not tops:
    print(99)  # no box found
else:
    print(len([r for r in rules if tops[0] - 54 <= r < tops[0] - 5]))
PY
)
  echo "trial $n: $count stray rules above the box"
  [ "$count" -gt 0 ] && bad=1
done
exit $bad
