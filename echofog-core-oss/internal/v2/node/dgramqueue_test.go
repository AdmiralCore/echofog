package node_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// A server holds many sessions, so its datagram queue ceiling is 1 MiB; a client keeps the mux
// default of 3 MiB (0 here means "default"). STREAM-FIX-6.
func TestProfileDatagramQueueBytesByRole(t *testing.T) {
	t.Parallel()
	if got := node.DefaultProfile(node.PlatformServer).DatagramQueueBytes(); got != 1<<20 {
		t.Fatalf("server ceiling = %d, want %d", got, 1<<20)
	}
	if node.ServerDatagramQueueBytes != 1<<20 {
		t.Fatalf("ServerDatagramQueueBytes = %d, want 1 MiB", node.ServerDatagramQueueBytes)
	}
	for _, p := range []node.Platform{node.PlatformDesktop, node.PlatformAndroid, node.PlatformIOS} {
		if got := node.DefaultProfile(p).DatagramQueueBytes(); got != 0 {
			t.Fatalf("%s ceiling = %d, want 0 (the mux default, 3 MiB)", p, got)
		}
	}
	if got := (node.Profile{}).DatagramQueueBytes(); got != 0 {
		t.Fatalf("zero profile ceiling = %d, want 0", got)
	}
}
