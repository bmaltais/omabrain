#!/bin/sh
# The check to run before calling work done: formatting, vet, and the suite
# against its time budget (docs/testing.md). The suite runs with -count=1 so
# the time is real work, not a cached result.
set -eu
cd "$(dirname "$0")/.."

# Seconds the suite may take. Measured 2026-12-17 on this machine: 2.1 to 2.4 s
# for `go test -count=1 ./...` once the terminal, shell and git tests were in.
# The budget is 5 s: about twice that. Going over it only warns, so a loaded
# machine does not fail the check; a real slowdown still shows. The aim of
# docs/testing.md is under 10 s.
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
	echo "warning: the suite is over its time budget" >&2
fi
