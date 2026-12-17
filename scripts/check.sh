#!/bin/sh
# The check to run before calling work done: formatting, vet, and the suite
# against its time budget (docs/testing.md). The suite runs with -count=1 so
# the time is real work, not a cached result.
set -eu
cd "$(dirname "$0")/.."

# Seconds the suite may take; the measured time is in docs/testing.md, whose aim
# is under 10 s. A loaded machine should not fail it, a real slowdown should.
BUDGET=${BUDGET:-5}

bad=$(gofmt -l .)
if [ -n "$bad" ]; then
	echo "gofmt: these files need formatting:" >&2
	echo "$bad" >&2
	exit 1
fi
go vet ./...

# Compile the test binaries first, so a cold build cache is not counted as
# test time.
go test -count=1 -run '^$' ./... >/dev/null

start=$(date +%s%N)
go test -count=1 ./... -timeout 30s
end=$(date +%s%N)

ms=$(( (end - start) / 1000000 ))
printf 'suite time: %d.%03d s (budget %d s)\n' $((ms / 1000)) $((ms % 1000)) "$BUDGET"
if [ "$ms" -gt $((BUDGET * 1000)) ]; then
	echo "the suite is over its time budget" >&2
	exit 1
fi
