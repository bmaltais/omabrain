#!/bin/sh
# Make MODEL the one running, shared model of the gx10, and wait until
# omabrain lists it as gx10-f5f4-MODEL ready (bench/README.md, "Add a model").
#   scripts/bench-swap.sh MODEL
# It stops EVERY other active text model on the host, on purpose: the gx10 holds
# one text model at a time, and a bench run must measure the model asked for
# alone. Services that are not text models (the sd-server) are not touched.
# Do not run it while something else uses a text model there.
set -eu
MODEL=${1:?usage: bench-swap.sh MODEL}
HOST=${HOST:-bernard@gx10-f5f4}
SD=${SD:-$HOME/.config/omarchy/plugins/io.github.bmaltais.startdgx/bin/startdgx}
TIMEOUT=${TIMEOUT:-900}
active=$("$SD" list "$HOST" | python3 -c '
import json, sys
print(" ".join(m["id"] for m in json.load(sys.stdin) if m.get("active") and m.get("kind") == "text"))')
for m in $active; do
	[ "$m" = "$MODEL" ] && continue
	echo "stopping $m"
	"$SD" stop "$HOST" "$m"
done
# No --make-room: it may stop other services. If the start fails for memory, stop the idle
# sd-server by hand (the only service the bench may stop) and run this again.
echo "starting $MODEL"
"$SD" start "$HOST" "$MODEL" >/dev/null
"$SD" share "$HOST" "$MODEL"
# omabrain uses only the models this machine's pairing connects: add it (a no-op when paired).
omarchy models pair "${HOST#*@}" "$MODEL" >/dev/null
# A scratch state folder keeps omabrain's logs and tool-check verdicts out of the real ones;
# the real config is only read, and the link lets the claude wrapper find its login.
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
ln -s "$HOME/.local/state/omarchy" "$scratch/omarchy"
# omabrain reads Omarchy's network listing, kept for 2 minutes: ask for a fresh one each time.
end=$(( $(date +%s) + TIMEOUT ))
while :; do
	omarchy models network --json >/dev/null 2>&1 || true
	if XDG_STATE_HOME=$scratch omabrain -p /brains 2>/dev/null | grep -E "^gx10-f5f4-$MODEL .* ready" >/dev/null; then
		echo "ready: gx10-f5f4-$MODEL"
		exit 0
	fi
	[ "$(date +%s)" -lt "$end" ] || { echo "gx10-f5f4-$MODEL did not become ready in ${TIMEOUT}s" >&2; exit 1; }
	sleep 15
done
