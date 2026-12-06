package convlog

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// kindWorld is a group the founder's log has written events of every kind into, and a member's log that
// applied them all. Each group has its own id; the events of two groups are alike but for it.
type kindWorld struct {
	founder, other account
	writer, reader *Log
	conv           Conv
	events         []*Event
	ids            []EventID
	groups         int
}

func newKindWorld(f *testing.F) *kindWorld {
	acc := func(seed byte) account {
		s := make([]byte, ed25519.SeedSize)
		s[0] = seed
		priv := ed25519.NewKeyFromSeed(s)
		pub := priv.Public().(ed25519.PublicKey)
		var pk types.PeerPublicKey
		copy(pk[:], pub)
		return account{pub: pub, priv: priv, id: types.PeerPubKeyToID(pk)}
	}
	w := &kindWorld{founder: acc(21), other: acc(22)}
	open := func(a account) *Log {
		db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil).WithMemTableSize(8 << 20))
		if err != nil {
			f.Fatal(err)
		}
		l := New(storage.NewBadgerStorage(db), a.pub, func(b []byte) ([]byte, error) { return ed25519.Sign(a.priv, b), nil })
		l.SetGroupRules(testRules{founder: w.founder.id})
		return l
	}
	w.writer, w.reader = open(w.founder), open(w.other)
	return w
}

// fresh starts a new group: the founder writes the script with the journal's own calls and the member's
// log must take every one of the events.
func (w *kindWorld) fresh(fail func(format string, args ...any)) {
	w.groups++
	w.conv = Group(fmt.Sprintf("kinds-%d", w.groups))
	w.events, w.ids = nil, nil
	l, c := w.writer, w.conv
	put := func(what string, raw []byte, id EventID, err error) EventID {
		if err != nil {
			fail("writing %s: %v", what, err)
			return id
		}
		if _, ok, err := w.reader.Ingest(c, raw); !ok || err != nil {
			fail("the reader did not apply %s: %v %v", what, ok, err)
		}
		e, _, err := Decode(raw)
		if err != nil {
			fail("decoding %s: %v", what, err)
		}
		w.events, w.ids = append(w.events, e), append(w.ids, id)
		return id
	}
	add := func(what string, f func() ([]byte, EventID, error)) EventID {
		raw, id, err := f()
		return put(what, raw, id, err)
	}
	add("roster", func() ([]byte, EventID, error) {
		return l.AppendKept(c, Draft{Kind: KindMember, Body: mustMarshal(roster(w.founder, "owner", w.other, "member"))})
	})
	add("role", func() ([]byte, EventID, error) { return l.AppendRole(c, &RoleDef{Id: "member", Perms: PermSend}) })
	msg := add("message", func() ([]byte, EventID, error) { return l.AppendMessage(c, "hello", 0, "", EventID{}, EventID{}) })
	add("attachment", func() ([]byte, EventID, error) {
		return l.AppendAttachment(c, "", goodAtt(), "file", EventID{}, EventID{})
	})
	add("edit", func() ([]byte, EventID, error) { return l.AppendEdit(c, msg, "edited") })
	add("react", func() ([]byte, EventID, error) { return l.AppendReact(c, msg, "👍", true) })
	add("pin", func() ([]byte, EventID, error) { return l.AppendPin(c, msg, true) })
	add("thread", func() ([]byte, EventID, error) { return l.AppendThreadTitle(c, msg, "title") })
	add("broadcast channel", func() ([]byte, EventID, error) {
		return l.AppendChannel(c, ChannelSpec{ID: "news", Name: "news", Broadcast: true})
	})
	poll := add("poll", func() ([]byte, EventID, error) {
		return l.AppendPoll(c, "", PollSpec{Question: "q?", Options: []string{"a", "b"}, Multi: true}, EventID{}, EventID{})
	})
	add("vote", func() ([]byte, EventID, error) { return l.AppendPollVote(c, poll, []uint32{0, 1}) })
	add("poll close", func() ([]byte, EventID, error) { return l.AppendPollClose(c, poll) })
	add("photo", func() ([]byte, EventID, error) { return l.AppendGroupPhoto(c, pngHdr(64, 64, 400)) })
	add("pixel settings", func() ([]byte, EventID, error) {
		return l.AppendPixelSettings(c, PixelSettings{Enabled: true, Width: PixelMinSide, Height: PixelMinSide, IntervalSecs: PixelMinInterval})
	})
	add("pixel", func() ([]byte, EventID, error) { return l.AppendPixel(c, 1, 1, 1) })
	add("avatar", func() ([]byte, EventID, error) { return l.AppendAvatarPose(c, 0, pngHdr(16, 16, 300)) })
	add("sound", func() ([]byte, EventID, error) { return l.AppendSound(c, "👍", opusFile(500, 0, 2000)) })
	add("reach", func() ([]byte, EventID, error) { return l.AppendReach(c, reachBody(1)) })
	add("member keys", func() ([]byte, EventID, error) { return l.AppendMemberKeys(c, kemOf(1)) })
	add("group meta", func() ([]byte, EventID, error) { return l.AppendGroupMeta(c, "name", "about") })
	add("member profile", func() ([]byte, EventID, error) { return l.AppendMemberProfile(c, "name", nil, nil) })
	add("group look", func() ([]byte, EventID, error) { return l.AppendGroupLook(c, nil, nil) })
	add("delete", func() ([]byte, EventID, error) { return l.AppendDelete(c, msg) })
}

// apply signs an event of the founder's own making (any kind, any body) after the ones the group has and
// gives it to the member's log; it reports whether the log took it.
func (w *kindWorld) apply(lamport uint64, kind uint32, ref uint8, body []byte) bool {
	var target []byte
	if ref > 0 {
		id := w.ids[int(ref-1)%len(w.ids)]
		target = id[:]
	}
	e := &Event{Conv: w.conv.ID[:], Author: w.founder.pub, Seq: w.reader.AuthorSeq(w.conv, w.founder.id) + 1,
		Lamport: lamport, Kind: kind, Target: target, Body: body}
	if err := Sign(e, func(b []byte) ([]byte, error) { return ed25519.Sign(w.founder.priv, b), nil }); err != nil {
		panic(err)
	}
	raw, err := Encode(e)
	if err != nil {
		return false
	}
	_, ok, _ := w.reader.Ingest(w.conv, raw)
	l, c := w.reader, w.conv
	_, _, _ = l.History(c, "", 50)
	_ = l.Channels(c)
	_ = l.Roles(c)
	_, _ = l.Meta(c)
	_, _ = l.Pins(c)
	return ok
}

const kindLamport = 1000

// kindOf folds the fuzzer's number into the kinds 1..24: a kind of that range stays as it is.
func kindOf(k uint32) uint32 { return 1 + (k-1)%24 }

// FuzzIngestKindBodies feeds signed events of every kind (the polls 19 and 20, the broadcast channel,
// the looks, the keys) with a body of the fuzzer's making: whatever the body, applying the event and
// reading the group back must not panic. The seeds are the bodies the journal itself writes, and every
// kind of them has to be applied.
func FuzzIngestKindBodies(f *testing.F) {
	w := newKindWorld(f)
	w.fresh(f.Fatalf)
	script, ids := w.events, w.ids
	type seed struct {
		kind uint32
		ref  uint8
		body []byte
	}
	var seeds []seed
	for _, e := range script {
		s := seed{kind: e.Kind, body: e.Body}
		for i, id := range ids {
			if bytes.Equal(e.Target, id[:]) {
				s.ref = uint8(i + 1)
			}
		}
		seeds = append(seeds, s)
	}
	seeds = append(seeds, seed{kind: KindClose})
	applied := map[uint32]bool{}
	for _, s := range seeds {
		w.fresh(f.Fatalf)
		if kindOf(s.kind) != s.kind {
			f.Fatalf("the seed of kind %d is fed as %d", s.kind, kindOf(s.kind))
		}
		if w.apply(kindLamport, s.kind, s.ref, s.body) {
			applied[s.kind] = true
		}
		f.Add(s.kind, s.ref, s.body)
	}
	// a second roster is refused by the log's own rules, so the demand is by kind and not by seed
	for _, s := range seeds {
		if !applied[s.kind] {
			f.Fatalf("no seed of kind %d is applied", s.kind)
		}
	}
	w.fresh(f.Fatalf)
	n := 0
	f.Fuzz(func(t *testing.T, kind uint32, ref uint8, body []byte) {
		n++
		if n%200 == 0 || w.reader.Closed(w.conv) {
			w.fresh(t.Fatalf)
		}
		w.apply(kindLamport+uint64(n%200), kindOf(kind), ref, body)
	})
}
