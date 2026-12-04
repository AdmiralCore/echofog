# Local copy of dgraph-io/badger

This is `github.com/dgraph-io/badger/v4` at `v4.9.0`, the version EchoFog already depended on,
copied whole from the module cache (only the editor settings in `.vscode/` are left out). License:
Apache-2.0, see `LICENSE`. `go.mod` of `echofog-core-oss` and `echofog-desktop-oss` points here
with a `replace` directive.

## Why

A compaction that could not create an output table was taken for a finished one: it removed its
input tables, and the keys that never reached an output table were gone, with no error anywhere.
Test: `internal/v2/store/compaction_loss_test.go`.

## Changes

Two, each needed on its own:

1. `levels.go`, `subcompact`: `defer inflightBuilders.Done(err)` evaluated `err` at once, while it
   was still nil, so the error of `table.CreateTable` was dropped. The argument is now read when the
   goroutine returns.
2. `y/y.go`, `Throttle`: the error of a finished worker went into a channel that `Do` reads too, at
   random. `subcompact` drops what `Do` returns, so a compaction with several output tables could
   still end without an error. `Done` now also remembers the first error and `Finish` returns it;
   `Done` no longer blocks when more workers fail than the channel holds.

## Upstream

Reported upstream: https://github.com/dgraph-io/badger/pull/2355 (open, read on 2026-12-04 at
head `9965508`). Change 1 is the same line as there. Change 2 is the same behaviour as its change
to `Throttle`; only the field names and comments differ. The pull request also changes things that
are not taken here:

- `levels.go`, `subcompact`: a builder that cannot start is finished and closed (memory kept by
  each retry otherwise);
- `levels.go`, `compactBuildTables`: when a subcompaction cannot start, wait for the started ones
  instead of returning while they run;
- `y/error.go`: `Wrap` keeps the error chain (`%+w`).

Nothing else differs from upstream. To review, diff this directory against the module cache of
`github.com/dgraph-io/badger/v4@v4.9.0`.
