package stage

import (
	"encoding/json"
	"testing"
)

// The decoders read what a modified client sends: they must never panic, and what they accept must satisfy the bounds.

func FuzzParseStage(f *testing.F) {
	f.Add([]byte(`{"n":1,"m":1,"sp":[]}`))
	f.Add([]byte(EncodeStage(Roster{N: 7, M: 1, Sp: peers(1, 4)})))
	f.Add([]byte(`{"n":2147483647,"m":0,"sp":["` + peer(3) + `"]}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		r, ok := ParseStage(json.RawMessage(raw))
		if !ok {
			return
		}
		if r.N == 0 || r.N > MaxEpoch || r.M > 1 || len(r.Sp) > MaxSpeakers {
			t.Fatalf("accepted out of bounds: %+v", r)
		}
		seen := map[string]bool{}
		for _, p := range r.Sp {
			if !WellFormedPeer(p) || seen[p] {
				t.Fatalf("accepted a bad peer list: %+v", r)
			}
			seen[p] = true
		}
		if back, ok := ParseStage(EncodeStage(r)); !ok || back.Hash() != r.Hash() {
			t.Fatalf("an accepted roster does not survive its own encoding: %+v", r)
		}
	})
}

func FuzzParseGiveTakeAndHand(f *testing.F) {
	f.Add([]byte(`{"p":"` + peer(1) + `","n":3}`))
	f.Add([]byte(`{"u":1}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if p, n, ok := ParseGiveTake(json.RawMessage(raw)); ok && (!WellFormedPeer(p) || n > MaxEpoch) {
			t.Fatalf("give accepted %q %d", p, n)
		}
		ParseHand(json.RawMessage(raw))
	})
}
