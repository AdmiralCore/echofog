package node

import (
	"net"
	"testing"
)

// The byte budget of a probe counts the bytes that moved: a read into a large buffer that returns 40 bytes spends 40,
// not the size of the buffer (SURV-6b: a carrier that reads many small records must not spend a budget it never used).
func TestBudgetConnCountsMovedBytesNotTheBuffer(t *testing.T) {
	t.Parallel()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	bc := &budgetConn{Conn: a}
	bc.left.Store(12288)
	go func() {
		for i := 0; i < 100; i++ {
			_, _ = b.Write(make([]byte, 40))
		}
	}()
	buf := make([]byte, 16384)
	for i := 0; i < 100; i++ {
		if _, err := bc.Read(buf); err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
	}
	if left := bc.left.Load(); left != 12288-100*40 {
		t.Fatalf("budget left %d, want %d", left, 12288-100*40)
	}
}
