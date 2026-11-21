package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/storage"
)

// INV-6b: left at zero, badger v4 takes a 256 MiB block cache in the Go heap, above the headroom of
// the soft memory limit the call service sets next to the rewind rings.
func TestNodeBadgerOptions_BlockCacheIsBounded(t *testing.T) {
	opts := nodeBadgerOptions(t.TempDir())
	if opts.BlockCacheSize != storage.DesktopBlockCacheSize {
		t.Fatalf("BlockCacheSize = %d, want %d", opts.BlockCacheSize, storage.DesktopBlockCacheSize)
	}
}
