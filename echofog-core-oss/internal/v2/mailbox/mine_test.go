package mailbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func mineInput() (queue, blob []byte) {
	queue, blob = make([]byte, QueueSize), make([]byte, 3730)
	for i := range queue {
		queue[i] = byte(i)
	}
	for i := range blob {
		blob[i] = byte(i % 251)
	}
	return queue, blob
}

// The nonces and hashes were computed apart from this code, from the preimage of services.md 5.2.
func TestTheMinedProofIsTheOneOfTheSpec(t *testing.T) {
	queue, blob := mineInput()
	for _, c := range []struct {
		bits  uint32
		nonce uint64
		hash  string
	}{
		{8, 34, "0069f904e9084a7f83d63f1423952f5a198f1cbd0bb2adea224f2843aada9c4a"},
		{16, 9847, "000067fc49882429de6f2f5bb621faef6b2f9ab89906cc5a4340db99b41a1d5e"},
	} {
		pow, err := minePow(context.Background(), queue, blob, c.bits)
		if err != nil || pow != c.nonce {
			t.Fatalf("bits %d: nonce %d, %v; want %d", c.bits, pow, err, c.nonce)
		}
		if h := PowHash(queue, blob, pow); hex.EncodeToString(h[:]) != c.hash || !ValidPow(queue, blob, pow, c.bits) {
			t.Fatalf("bits %d: hash %x", c.bits, h)
		}
	}
}

// The blob is hashed once for a whole mining, not once for every try: a large letter must not make each
// of the million tries large.
func TestMiningHashesTheBlobOnce(t *testing.T) {
	queue, blob := mineInput()
	hashed := 0
	hashBlob = func(b []byte) [32]byte { hashed++; return sha256.Sum256(b) }
	t.Cleanup(func() { hashBlob = sha256.Sum256 })
	if _, err := minePow(context.Background(), queue, blob, 8); err != nil {
		t.Fatal(err)
	}
	if hashed != 1 {
		t.Fatalf("the blob was hashed %d times", hashed)
	}
}

func BenchmarkMinePow(b *testing.B) {
	queue, blob := mineInput()
	for b.Loop() {
		if _, err := minePow(context.Background(), queue, blob, 16); err != nil {
			b.Fatal(err)
		}
	}
}
