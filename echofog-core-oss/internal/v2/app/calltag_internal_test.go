package app

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/echofog/echofog-core/internal/services/call"
)

// The core's call journal knows a call by its room, which is made from the secret: every other line of the call, the
// window's included, must carry the fingerprint of the same.
func TestTheFingerprintOfACallIsThatOfItsRoom(t *testing.T) {
	const secret = "0123456789abcdef0123456789abcdef"
	room, _ := call.DeriveRoom(secret)
	h := sha256.Sum256([]byte(room))
	want := hex.EncodeToString(h[:4])
	if got := CallTag(secret); got != want {
		t.Fatalf("CallTag = %q, the room's is %q", got, want)
	}
	if got := dlCallID(secret); got != want {
		t.Fatalf("the delivery journal writes %q, not %q", got, want)
	}
	if CallTag("") != "" {
		t.Fatal("a fingerprint of no call")
	}
}
