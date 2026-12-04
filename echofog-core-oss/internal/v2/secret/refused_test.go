package secret_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/awnumar/memcall"
	"github.com/awnumar/memguard"
)

// A region the system refuses to lock is used, wiped and released like any other. The size is far
// beyond the budget a process has by default on Windows; where the system locks it, there is
// nothing to check.
func TestARegionTooBigToLockIsUsedAndReleased(t *testing.T) {
	const size = 64 << 20
	page, err := memcall.Alloc(size)
	if err != nil {
		t.Fatalf("Alloc: %v", err)
	}
	refusal := memcall.TryLock(page)
	if refusal == nil {
		_ = memcall.Unlock(page)
	}
	if err := memcall.Free(page); err != nil {
		t.Fatalf("Free: %v", err)
	}
	if refusal == nil {
		t.Skip("this system locks 64 MiB")
	}
	// the error reaches journals: the size and the reason, no address
	if msg := refusal.Error(); strings.Contains(msg, "0x") || !strings.Contains(msg, fmt.Sprintf("%d bytes", size)) {
		t.Fatalf("refusal %q", msg)
	}

	buf := memguard.NewBuffer(size)
	buf.Bytes()[size-1] = 1
	buf.Destroy()
	if buf.IsAlive() {
		t.Fatal("the buffer was not released")
	}
}
