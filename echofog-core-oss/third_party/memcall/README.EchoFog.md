# Local copy of awnumar/memcall

This is `github.com/awnumar/memcall` at `v0.4.0`, the version EchoFog already depended on (it is
used by `memguard`), copied whole from the module cache. License: Apache-2.0, see `LICENSE`.
`go.mod` of `echofog-core-oss` and `echofog-desktop-oss` points here with a `replace` directive.

## The one change: a refused lock is not fatal

`memguard` panics when `memcall.Lock` fails. Some of those calls are made while it holds the very
lock its panic handler takes, so the process hangs instead; where it does not hang, the handler has
already wiped every enclave of the process. Systems with a small locked-memory budget (Android:
`RLIMIT_MEMLOCK` is often 64 KiB) reach this in normal use.

- In every `memcall_<platform>.go`, `Lock` and `Unlock` are renamed to `lockPages` and
  `unlockPages`; their bodies are unchanged.
- `refused.go` (new) provides `Lock`, `Unlock`, `TryLock`, `Refused` and `OnRefused`. A refused region stays
  in ordinary pages: allocation, guard pages, canary and wiping work as before. The log gets one
  line per process, without values or addresses.
- The error of a refused lock, as `TryLock`, `Refused` and `OnRefused` give it, names the size and
  the reason only; the platform's own text carries the address of the region.

Nothing else differs from upstream. To review, diff this directory against the module cache of
`github.com/awnumar/memcall@v0.4.0`.
