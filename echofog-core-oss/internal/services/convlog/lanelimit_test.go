package convlog

import (
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"testing"
)

// laneVotes are n votes of x, each in a lane of its own, with a later clock than the one before.
func laneVotes(t *testing.T, x account, c Conv, poll EventID, n int) [][]byte {
	t.Helper()
	var out [][]byte
	for i := 1; i <= n; i++ {
		e := &Event{Conv: c.ID[:], Author: x.pub, Lane: binary.BigEndian.AppendUint64(nil, uint64(i)), Seq: 1, Lamport: uint64(10 + i),
			TsMs: 1, Kind: KindPollVote, Target: poll[:], Body: encodeBody(&PollVoteBody{Choices: []uint32{uint32(i % 3)}})}
		if err := Sign(e, func(b []byte) ([]byte, error) { return ed25519.Sign(x.priv, b), nil }); err != nil {
			t.Fatal(err)
		}
		raw, err := Encode(e)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, raw)
	}
	return out
}

func writersOf(l *Log, c Conv, a account) int {
	n := 0
	for _, h := range l.Want(c).GetWant().GetHave() {
		if string(h.GetAuthor()) == string(a.id[:]) {
			n++
		}
	}
	return n
}

// A member who signs every vote in a new lane is held to maxLanes of them, and which ones count does
// not depend on the order they came in.
func TestAnAuthorIsHeldToMaxLanes(t *testing.T) {
	w := newPollWorld(t, "lane-limit")
	_, poll := w.post(t, false)
	votes := laneVotes(t, w.x, w.c, poll, 40)
	reversed := make([][]byte, len(votes))
	shuffled := append([][]byte(nil), votes...)
	for i := range votes {
		reversed[len(votes)-1-i] = votes[i]
	}
	rand.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	nodes := []*Log{w.lf, w.ly, w.ls}
	for i, order := range [][][]byte{votes, reversed, shuffled} {
		for _, raw := range order {
			_, _, _ = nodes[i].Ingest(w.c, raw)
		}
		nodes[i].RebuildIfNeeded(w.c)
	}
	for i, l := range nodes {
		if full, tomb := bodies(t, l, w.c, KindPollVote); full != maxLanes-1 || tomb != 0 {
			t.Fatalf("node %d: bodies %d, tombstones %d", i, full, tomb)
		}
		if n := writersOf(l, w.c, w.x); n != maxLanes-1 {
			t.Fatalf("node %d names %d lanes", i, n)
		}
		if string(l.Digest(w.c)) != string(w.lf.Digest(w.c)) || tally(t, l, w.c, poll) != tally(t, w.lf, w.c, poll) {
			t.Fatalf("node %d differs: %s / %s", i, tally(t, l, w.c, poll), tally(t, w.lf, w.c, poll))
		}
		if _, _, err := l.Ingest(w.c, votes[39]); !errors.Is(err, ErrTooManyLanes) {
			t.Fatalf("a lane over the limit: %v", err)
		}
	}
}

// A device whose lane would be one over the limit is told so, and writes nothing.
func TestADeviceOverTheLaneLimitDoesNotWrite(t *testing.T) {
	w := newPollWorld(t, "lane-limit-own")
	_, poll := w.post(t, false)
	ingestAll(w.lx, w.c, laneVotes(t, w.x, w.c, poll, maxLanes-1))
	w.lx.SetLane(func() []byte { return []byte("one more") })
	if _, _, err := w.lx.AppendMessage(w.c, "hello", 0, "", EventID{}, EventID{}); !errors.Is(err, ErrTooManyLanes) {
		t.Fatalf("the seventeenth lane wrote: %v", err)
	}
	w.lx.SetLane(nil)
	say(t, w.lx, w.c, "lane 0 still writes")
}
