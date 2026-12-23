#!/bin/sh
# The check to run before calling work done: formatting, vet, and the suite
# against its time budget (docs/testing.md). The suite runs with -count=1 so
# the time is real work, not a cached result.
set -eu
cd "$(dirname "$0")/.."

# Seconds the suite should take; the measured time is in docs/testing.md. The
# machine is shared and often busy (owner, 2026-12-17: speed tests are not
# reliable on it), so going over is reported, with the load, and does not fail
# the check: read the number, and look into a slowdown that holds on a quiet machine.
BUDGET=${BUDGET:-5}

bad=$(gofmt -l .)
if [ -n "$bad" ]; then
	echo "gofmt: these files need formatting:" >&2
	echo "$bad" >&2
	exit 1
fi
go vet ./...

# The tier map (docs/tiers.json, docs/architecture.md "Tiers"): upward edges,
# cycles, packages with no tier, purity and reach breaks. It prints each failure.
if ! go run ./scripts/tiers --check; then
	echo "tiers: the check failed; run 'go run ./scripts/tiers' for the full report" >&2
	exit 1
fi

# Compile the test binaries first, so a cold build cache is not counted as
# test time.
go test -count=1 -run '^$' ./... >/dev/null

start=$(date +%s%N)
go test -count=1 ./... -timeout 30s
end=$(date +%s%N)

ms=$(( (end - start) / 1000000 ))
printf 'suite time: %d.%03d s (budget %d s)\n' $((ms / 1000)) $((ms % 1000)) "$BUDGET"
if [ "$ms" -gt $((BUDGET * 1000)) ]; then
	echo "warning: the suite is over its time budget (load average $(cut -d' ' -f1-3 /proc/loadavg))" >&2
fi
