#!/usr/bin/env bash
# Builds the stable omabrain from a clean main into ~/.local/bin (or $PREFIX).
# A change under work runs from its own worktree with `go run ./cmd/omabrain`,
# so a broken change never breaks the omabrain you are working in.
set -euo pipefail
cd "$(dirname "$0")/.."

branch=$(git rev-parse --abbrev-ref HEAD)
if [[ "${1:-}" != "--any" ]]; then
	[[ "$branch" == main ]] || { echo "install: on $branch, not main (pass --any to install it anyway)" >&2; exit 1; }
	[[ -z "$(git status --porcelain)" ]] || { echo "install: the tree has changes (pass --any to install it anyway)" >&2; exit 1; }
fi

dest="${PREFIX:-$HOME/.local/bin}/omabrain"
mkdir -p "$(dirname "$dest")"
go build -trimpath -o "$dest.new" ./cmd/omabrain
mv -f "$dest.new" "$dest"
echo "installed $dest from $branch $(git rev-parse --short HEAD)"
