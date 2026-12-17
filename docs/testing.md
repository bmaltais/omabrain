# Testing

The owner found tmk-os slow to test. omabrain keeps its tests fast by design.

## Why tmk-os tests were slow

These numbers were measured at tmk commit `55c8489` on 2026-12-17:
- 171 test files held 66,000 lines, against 41,000 lines of host code.
- 99 of the 171 files used the weights engine. Each engine process takes about 2 GB, so memory capped parallel runs.
- The fast suite took about 13 minutes at 8 workers.
- Each security rule brought hostile-case tests.
- Most changes went through one 4,180-line file (`tmk/cockpit.py`), so most changes needed the full suite.
- Tests that waited on the clock failed under load.

## Rules

- **The suite has a time budget.** The check script runs `go test ./...` with a timeout, and fails when the suite takes longer than its budget. The budget is set from the first real measurement. The aim is under 10 s.
- **No test calls a real model.** Tests replay recorded streams from `testdata/streams/`. A recording comes from one real call, made once by hand.
- **Live tests are separate.** Tests that call a real CLI or server have the `live` build tag. They run only on demand.
- **Logic is pure.** Routing, composing, parsing, and dialect are functions from data to data. They get table tests.
- **The clock is a parameter.** No test sleeps.
- **Few rules, few tests.** Three guards need a few tests each.

## Impacted tests

`go test` caches the result of each package whose inputs have not changed. A rerun therefore tests only the packages a change touched, and the packages that import them.
