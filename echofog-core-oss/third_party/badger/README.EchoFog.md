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

- `levels.go`, `subcompact`: `defer inflightBuilders.Done(err)` evaluated `err` at once, while it
  was still nil, so the error of `table.CreateTable` was dropped. The argument is now read when the
  goroutine returns.

Nothing else differs from upstream. To review, diff this directory against the module cache of
`github.com/dgraph-io/badger/v4@v4.9.0`.
