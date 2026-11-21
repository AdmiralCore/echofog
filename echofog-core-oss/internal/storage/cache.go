package storage

// DesktopBlockCacheSize is the badger block cache of a desktop node. Left at zero in the options,
// badger v4 takes 256 MiB, and the cache lives in the Go heap: next to the 200 MB rewind rings it
// would push the live heap past the soft memory limit the call service sets (rings + 128 MiB,
// STREAM-INV-6), and the collector would run at its limit. 32 MiB keeps the cache inside that
// headroom next to the rest of the node (about 54 MB alive outside the rings on a 2K144 viewer).
// A miss costs one decompression of a 4 KiB block from the mmapped table, so the history still reads
// fast. Phones use their own smaller value (internal/v2/store, platforms.md §1.2).
const DesktopBlockCacheSize = 32 << 20
