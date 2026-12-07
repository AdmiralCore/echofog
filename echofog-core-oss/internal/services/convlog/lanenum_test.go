package convlog

import (
	"crypto/ed25519"
	"testing"
)

// A lane is a number 1..63: an event with any other lane is no event, so an author has at most 63 lanes on every copy,
// whatever order the events come in.
func TestALaneIsANumber(t *testing.T) {
	w := newPollWorld(t, "lane-number")
	_, poll := w.post(t, false)
	vote := func(lane []byte) []byte {
		e := &Event{Conv: w.c.ID[:], Author: w.x.pub, Lane: lane, Seq: 1, Lamport: 10, TsMs: 1, Kind: KindPollVote,
			Target: poll[:], Body: encodeBody(&PollVoteBody{Choices: []uint32{0}})}
		if err := Sign(e, func(b []byte) ([]byte, error) { return ed25519.Sign(w.x.priv, b), nil }); err != nil {
			t.Fatal(err)
		}
		raw, err := Encode(e)
		if err != nil {
			return nil
		}
		return raw
	}
	for _, bad := range [][]byte{{0}, {64}, {255}, {1, 1}, []byte("12345678")} {
		if raw := vote(bad); raw != nil {
			if _, _, err := w.ly.Ingest(w.c, raw); err == nil {
				t.Fatalf("lane %x was taken", bad)
			}
		}
	}
	for n := 0; n < 256; n++ {
		if raw := vote([]byte{byte(n)}); raw != nil {
			_, _, _ = w.ly.Ingest(w.c, raw)
		}
	}
	if full, _ := bodies(t, w.ly, w.c, KindPollVote); full != maxLane {
		t.Fatalf("%d votes of one author are kept", full)
	}
}
