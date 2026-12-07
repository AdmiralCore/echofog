package media

import (
	"bytes"
	"testing"
)

// A sender that starts its sequence numbers again (restart, rejoin, a call key it already used) seals the same
// header under the same key: the nonce is random, so it does not repeat.
func TestSameUnitSealedTwiceHasAnotherNonce(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	unit := &MediaPacket{Kind: 1, Seq: 0, StreamID: "s", Payload: []byte("frame")}
	nonce := func() []byte {
		t.Helper()
		frags, err := SealUnit(unit, key)
		if err != nil {
			t.Fatal(err)
		}
		p, err := Decode(frags[0])
		if err != nil {
			t.Fatal(err)
		}
		return p.Payload[:gcmNonceLen]
	}
	if bytes.Equal(nonce(), nonce()) {
		t.Fatal("the nonce repeated under the same media key")
	}
}
