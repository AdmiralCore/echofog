# anet: stand-in for github.com/wlynxg/anet

The module replaces `github.com/wlynxg/anet` v0.0.5 (`replace` in `echofog-core-oss/go.mod`). pion
(`pion/transport/*/stdnet`) imports it to list network interfaces.

## Why

On Android the original reaches into `net.zoneCache` and `golang.org/x/net/internal/socket.zoneCache` by
`//go:linkname` and writes to them. The linker of Go refuses that, and building with `-checklinkname=0` takes the
check off the whole binary. A change of those structures would then break the build silently.

## What it does

- With a source (`SetSource`, set by `mobile` from the `LocalAddrs` callback of the host) the interfaces are made
  of those addresses: one loopback and one other interface. IPv6 link-local addresses are left out (they need the
  name of a real interface).
- Without a source the package `net` answers, as the original does on every system but Android.

It does not read netlink and holds no code of the original. The public names are the original's, so pion compiles
unchanged. `LICENSE` is the original's (BSD-3-Clause), kept because the names follow it.

`internal/mobilecheck` fails when a dependency of the phone's build reaches into another package by `linkname`.
