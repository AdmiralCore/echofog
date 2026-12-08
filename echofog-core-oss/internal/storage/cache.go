package storage

// DesktopBlockCacheSize is the badger block cache of each database a desktop node opens (the v1
// node database and the v2 store, so twice this in one process). Left at zero in the options,
// badger v4 takes 256 MiB per database, and the cache lives in the Go heap: next to the 200 MiB
// rewind rings it would push the live heap past the soft memory limit the call service sets
// (rings + 128 MiB, STREAM-INV-6), and the collector would run at its limit. Badger cannot run
// without the cache (Snappy compression is on), so it is bounded instead: 2 x 16 MiB fits in that
// headroom next to the rest of the node (about 54 MB alive outside the rings on a 2K144 viewer).
// A miss costs one decompression of a 4 KiB block from the mmapped table, so the history still
// reads fast. Phones use their own smaller value (internal/v2/store, platforms.md §1.2).
const DesktopBlockCacheSize = 16 << 20

// ServerBlockCacheSize is the badger block cache of the v2 store a server node opens (relay,
// mailbox, dht-server; cmd/efv2 and internal/v2/servernode). A server has no rewind rings and no
// soft memory limit, so it is not bound to the desktop's 16 MiB cap, which exists only to fit the
// rings next to the memory limit (INV-6b). 64 MiB serves the mailbox's hot reads from memory at a
// modest Go-heap cost on a VPS; the operator of a RAM-rich mailbox may raise it if profiling says
// so (INV-6B-VPS).
const ServerBlockCacheSize = 64 << 20

// DesktopDatabases is how many badger databases a desktop node keeps open at once.
const DesktopDatabases = 2
