#!/bin/sh
# The worker bench (bench/README.md): scripts/bench.sh BRAIN [STYLE] [RUNS]
#   BRAIN  the brain's name, such as gx10-f5f4-qwen3.8-27b-abliterated-tensorfold
#   STYLE  standard, worker, or standard,worker (default); "ladder" climbs the levels (go run ./bench run --ladder)
#   RUNS   runs for each task and style (default 2)
# Other subcommands: `go run ./bench check -results DIR -run ID`, `go run ./bench summary DIR...`, `go run ./bench regrade DIR...`.
set -eu
cd "$(dirname "$0")/.."
[ $# -ge 1 ] || { sed -n '2,6p' "$0" >&2; exit 2; }
[ "${2:-}" = ladder ] && exec go run ./bench run --brain "$1" --ladder
exec go run ./bench run --brain "$1" --style "${2:-standard,worker}" --runs "${3:-2}"
