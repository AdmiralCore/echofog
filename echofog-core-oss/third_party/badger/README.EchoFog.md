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

Two against the loss of keys, each needed on its own:

1. `levels.go`, `subcompact`: `defer inflightBuilders.Done(err)` evaluated `err` at once, while it
   was still nil, so the error of `table.CreateTable` was dropped. The argument is now read when the
   goroutine returns.
2. `y/y.go`, `Throttle`: the error of a finished worker went into a channel that `Do` reads too, at
   random. `subcompact` drops what `Do` returns, so a compaction with several output tables could
   still end without an error. `Done` now also remembers the first error and `Finish` returns it;
   `Done` no longer blocks when more workers fail than the channel holds.

Two more, taken from dgraph-io/badger#2355 by green-0-rabbit:

3. `levels.go`, `subcompact`: a builder that cannot start is finished and closed, so a compaction
   that keeps failing does not keep its memory.
4. `levels.go`, `compactBuildTables`: when a subcompaction cannot start, the ones already started
   are waited for, instead of returning while they run.

One of our own, for the store:

5. `options.go` and `db.go`: `Options.OnDirectoryLocked` runs in `Open` while the directory lock is
   held and before any file is opened. The store repairs there the half-written tables and removes
   the empty memtable and value log a killed process
   left (dgraph-io/badger#2207); done before the lock, that removed the files a running process had
   just made. Not run for a read-only, in-memory or unguarded open. Test:
   `internal/v2/store/lock_open_test.go`.

## Upstream

https://github.com/dgraph-io/badger/pull/2355 by green-0-rabbit (open, read on 2026-12-04 at head
`9965508`). Changes 1, 3 and 4 are its lines; change 2 is the same behaviour as its change to
`Throttle`, with other field names and comments. Not taken: `y/error.go`, where `Wrap` keeps the
error chain (`%+w`). Same license, Apache-2.0; the license headers are as upstream has them, and every changed file
carries a note that EchoFog modified it (section 4 (b) of the license).

Nothing else differs from upstream. To review, diff this directory against the module cache of
`github.com/dgraph-io/badger/v4@v4.9.0`.
