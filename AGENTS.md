# Working on omabrain

omabrain is a Go terminal that blends many AI models into one coding agent on Omarchy. Read [docs/README.md](docs/README.md) before changing anything.

## Rules

- **The spec leads the code.** A change of behavior updates its page in `docs/` in the same PR. A new decision goes into `docs/decisions.md` with its date, maker, confidence, and basis.
- **Tests stay fast.** `go test ./...` must pass within the time budget in [docs/testing.md](docs/testing.md). No test calls a real model. Tests replay recordings from `testdata/streams/`. Tests that need a real CLI or server get the `live` build tag.
- **Logic stays pure.** Routing, composing, parsing, and dialect take data and return data. Input and output belong in the transports, the tools, and `internal/term`.
- **Standards first.** Follow [docs/standards.md](docs/standards.md). A departure from a standard needs a row in its departures table.
- **One protocol.** Every brain answers in the JSON action protocol of [docs/tool-loop.md](docs/tool-loop.md). The one exception is a native brain (`mode = "native"`, `copilot-native`, `grok-native`, `agy-native`, `claude-native`): its CLI runs its own tools and omabrain approves each call by a fixed rule, records it and shows it ([docs/tool-loop.md](docs/tool-loop.md), "Native brains").
- **Keys never leave the process.** Store only a key's variable name or file path. Never print, log, or record a key.
- **Issue first, grounded.** Open a GitHub issue before any change that updates the omabrain code (owner, 2026-12-19). The order is fixed: first a research phase (phase 1) on the code and docs — how the affected parts work today, what the change would touch; then write the issue with that grounded information (what changes, why, which files, the constraint it must respect); only then start the work on a branch. The PR references the issue.

## Finishing work

- **Greptile is the review.** Do not run a separate cross-model review (owner, 2026-12-19); Greptile's feedback replaces it. Open the PR and address only what Greptile reports. When Greptile is out of credits (a PR gets no review, or a comment says the plan's credits are used up), run the cross-model review instead — a `critic` subagent — on the diff before opening the PR, and address what it reports. Direct the reviewer to a model that did not write the code: name the model in the subagent brief, or pin the omabrain router itself (`omabrain --brain NAME --model MODEL -p "review this diff"`, the `review` role in `roles.toml` for a standing pick). Same-model review is the last resort.
- **Address Greptile before merging.** Greptile reviews every PR. Before a merge, read its review and inline comments (`gh pr view N --comments`, `gh api repos/bmaltais/omabrain/pulls/N/comments`), fix what is right in the PR, and reply to what you reject with the reason. Wait for its review to appear; do not merge ahead of it. This overrides the usual "don't wait on CI" habit.
- **Merge, build and install when done.** Merge the PR into `main`, update the local `main`, and run `scripts/install.sh` so `~/.local/bin/omabrain --version` reports the merged commit.

## Git

Branch off `main` and open a PR. The repo is public (MIT, see [LICENSE](LICENSE)): never commit secrets, private paths or hostnames beyond what the docs already need.
