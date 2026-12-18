#!/usr/bin/env bash
# Installs or updates omabrain from source, the same way every time:
# clones the repo if it is missing, brings main up to date, and builds it into
# ~/.local/bin/omabrain (scripts/install.sh). Needs git and Go.
#
# While the repo is private, run it through gh, which is signed in:
#   gh api repos/bmaltais/omabrain/contents/scripts/get.sh -H 'Accept: application/vnd.github.raw' | bash
# Once it is public, the same script runs with curl:
#   curl -fsSL https://raw.githubusercontent.com/bmaltais/omabrain/main/scripts/get.sh | bash
# OMABRAIN_SRC picks the clone (default ~/github/omabrain); PREFIX the bin folder.
set -euo pipefail

src="${OMABRAIN_SRC:-$HOME/github/omabrain}"
url="https://github.com/bmaltais/omabrain.git"

for tool in git go; do
	command -v "$tool" >/dev/null || { echo "get: $tool is needed (on Omarchy: omarchy install $tool, or pacman -S $tool)" >&2; exit 1; }
done

if [[ ! -d "$src/.git" ]]; then
	echo "get: cloning into $src"
	if command -v gh >/dev/null; then gh repo clone bmaltais/omabrain "$src"; else git clone "$url" "$src"; fi
fi

# The clone may be on another branch with work in progress: build main without
# touching it, from a worktree kept for installs in the cache folder (it keeps
# the git revision that the banner shows).
git -C "$src" fetch --quiet origin main
wt="${XDG_CACHE_HOME:-$HOME/.cache}/omabrain/install"
if [[ ! -d "$wt" ]]; then
	mkdir -p "$(dirname "$wt")"
	git -C "$src" worktree add --quiet --detach "$wt" origin/main
else
	git -C "$wt" checkout --quiet --detach origin/main
fi
cd "$wt"
dest="${PREFIX:-$HOME/.local/bin}/omabrain"
mkdir -p "$(dirname "$dest")"
go build -trimpath -o "$dest.new" ./cmd/omabrain
mv -f "$dest.new" "$dest"
echo "installed $dest from main $(git rev-parse --short HEAD)"
case ":$PATH:" in *":$(dirname "$dest"):"*) ;; *) echo "get: add $(dirname "$dest") to your PATH" >&2 ;; esac
