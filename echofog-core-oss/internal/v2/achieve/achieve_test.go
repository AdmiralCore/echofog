package achieve_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/internal/v2/achieve"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const (
	me    = "aa" + "00000000000000000000000000000000000000000000000000000000000000"
	other = "bb" + "00000000000000000000000000000000000000000000000000000000000000"
)

var (
	noon = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
	mid  = time.Date(2026, 3, 1, 0, 30, 0, 0, time.UTC).UnixMilli()
	day  = int64(24 * time.Hour / time.Millisecond)
)

func text(author string, ts int64) convlog.Message {
	return convlog.Message{Author: author, TS: ts, Kind: "text"}
}

func collect(convs ...[]convlog.Message) map[string]achieve.Item {
	c := achieve.New(achieve.Options{Self: me})
	for _, m := range convs {
		c.Conversation(m)
	}
	out := map[string]achieve.Item{}
	for _, it := range c.Items() {
		out[it.ID] = it
	}
	return out
}

func TestMessagesAndMidnightCountMySignedMessages(t *testing.T) {
	var conv []convlog.Message
	for i := 0; i < 1000; i++ {
		conv = append(conv, text(me, noon))
	}
	for i := 0; i < 50; i++ {
		conv = append(conv, text(me, mid))
	}
	conv = append(conv, text(other, noon)) // somebody else's message is not mine
	conv = append(conv, convlog.Message{Author: me, TS: noon, Kind: "text", Deleted: true})
	conv = append(conv, convlog.Message{Author: me, TS: noon, Kind: "text", Legacy: true})
	conv = append(conv, convlog.Message{Author: me, TS: noon, Kind: "system"})
	conv = append(conv, convlog.Message{Author: me, TS: noon, Kind: "call"})
	conv = append(conv, convlog.Message{Author: me, TS: noon, Kind: "file"})

	got := collect(conv)
	m := got[achieve.IDMessages1000]
	require.Equal(t, achieve.KindPersonal, m.Kind)
	require.Equal(t, 1000, m.Progress) // 1000 text + 1 file, capped at the goal
	require.Equal(t, 1000, m.Goal)
	require.True(t, m.Unlocked)

	midnight := got[achieve.IDMidnight50]
	require.Equal(t, 50, midnight.Progress)
	require.True(t, midnight.Unlocked)

	small := collect([]convlog.Message{text(me, noon), text(me, noon), text(me, noon),
		{Author: me, TS: noon, Kind: "file"}})
	require.Equal(t, 4, small[achieve.IDMessages1000].Progress)
}

func TestMidnightIsTheSignedHourInUTC(t *testing.T) {
	before := time.Date(2026, 3, 1, 23, 59, 0, 0, time.UTC).UnixMilli()
	after := time.Date(2026, 3, 1, 4, 0, 0, 0, time.UTC).UnixMilli()
	var conv []convlog.Message
	for i := 0; i < 50; i++ {
		conv = append(conv, text(me, before), text(me, after))
	}
	got := collect(conv)
	require.Zero(t, got[achieve.IDMidnight50].Progress, "the reading device's time zone must not decide")
}

func TestComboMasterNeedsFiveDistinctPeopleAndMe(t *testing.T) {
	base := int64(1_700_000_000_000)
	react := func(by []string, at []int64) convlog.Message {
		return convlog.Message{Author: other, TS: base, Kind: "text",
			Reactions: []convlog.Reaction{{Emoji: "🔥", Count: len(by), By: by, At: at}}}
	}
	got := collect([]convlog.Message{
		react([]string{"a", "b", "c", "d", "e"}, []int64{base, base + 1000, base + 2000, base + 3000, base + 4000}),
	})
	require.False(t, got[achieve.IDComboMaster].Unlocked, "five other people are not my combo")

	got = collect([]convlog.Message{
		react([]string{"a", "b", "c", "d", me}, []int64{base, base + 1000, base + 2000, base + 3000, base + 4000}),
	})
	require.True(t, got[achieve.IDComboMaster].Unlocked)
	require.Equal(t, base+4000, got[achieve.IDComboMaster].At)

	// the fifth is outside the 60 s window: no burst
	got = collect([]convlog.Message{
		react([]string{"a", "b", "c", "d", me}, []int64{base, base + 1000, base + 2000, base + 3000, base + 60_001}),
	})
	require.False(t, got[achieve.IDComboMaster].Unlocked)
}

func TestYearTogetherCountsTheSignedSpan(t *testing.T) {
	start := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
	got := collect([]convlog.Message{text(me, start), text(other, start+364*day)})
	require.False(t, got[achieve.IDYearTogether].Unlocked)
	require.Equal(t, 364, got[achieve.IDYearTogether].Progress)

	got = collect([]convlog.Message{text(me, start), text(other, start+365*day)})
	y := got[achieve.IDYearTogether]
	require.True(t, y.Unlocked)
	require.Equal(t, achieve.KindShared, y.Kind)
	require.Equal(t, 365, y.Progress)
	require.Equal(t, start+365*day, y.At)
}

func TestFirstCallIsTheFirstSignedInvitation(t *testing.T) {
	base := int64(1_700_000_000_000)
	call := convlog.Message{Author: other, TS: base + 5000, Kind: "call"}
	got := collect([]convlog.Message{{Author: other, TS: base, Kind: "text"}, call})
	require.True(t, got[achieve.IDFirstCall].Unlocked)
	require.Equal(t, base+5000, got[achieve.IDFirstCall].At)

	got = collect([]convlog.Message{{Author: other, TS: base, Kind: "call", Deleted: true}})
	require.False(t, got[achieve.IDFirstCall].Unlocked)
}

func TestCircleNeedsTenPeopleIncludingMe(t *testing.T) {
	var conv []convlog.Message
	authors := []string{me, "p1", "p2", "p3", "p4", "p5", "p6", "p7", "p8", "p9"}
	for i, a := range authors {
		conv = append(conv, text(a, int64(i+1)))
	}
	got := collect(conv)
	require.True(t, got[achieve.IDCircle10].Unlocked)
	require.Equal(t, 10, got[achieve.IDCircle10].Progress)
	require.Equal(t, int64(10), got[achieve.IDCircle10].At)

	got = collect(conv[:9])
	require.False(t, got[achieve.IDCircle10].Unlocked)
	require.Equal(t, 9, got[achieve.IDCircle10].Progress)
}

func TestHidePersonalLeavesOnlyShared(t *testing.T) {
	base := int64(1_700_000_000_000)
	c := achieve.New(achieve.Options{Self: me, HidePersonal: true})
	c.Conversation([]convlog.Message{text(me, base), text(me, mid),
		{Author: other, TS: base, Kind: "call"}})
	items := c.Items()
	require.Len(t, items, 3)
	for _, it := range items {
		require.Equal(t, achieve.KindShared, it.Kind)
		require.NotEqual(t, achieve.IDMessages1000, it.ID)
	}
}

func TestItemsAreInDisplayOrder(t *testing.T) {
	items := achieve.New(achieve.Options{Self: me}).Items()
	want := []string{achieve.IDMessages1000, achieve.IDMidnight50, achieve.IDComboMaster,
		achieve.IDYearTogether, achieve.IDFirstCall, achieve.IDCircle10}
	require.Len(t, items, len(want))
	for i, id := range want {
		require.Equal(t, id, items[i].ID)
	}
}

// ---- the log, where signatures are checked ------------------------------------------------------

type account struct {
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
	id   types.PeerID
}

func newAccount(t *testing.T) account {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	var pk types.PeerPublicKey
	copy(pk[:], pub)
	return account{pub: pub, priv: priv, id: types.PeerPubKeyToID(pk)}
}

func newLog(t *testing.T, a account) *convlog.Log {
	t.Helper()
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	require.NoError(t, err)
	st := storage.NewBadgerStorage(db)
	t.Cleanup(st.Close)
	return convlog.New(st, a.pub, func(b []byte) ([]byte, error) { return ed25519.Sign(a.priv, b), nil })
}

func rawEvent(t *testing.T, c convlog.Conv, author ed25519.PublicKey, seq, lamport uint64, ts int64, sign func([]byte) ([]byte, error)) []byte {
	t.Helper()
	body, err := proto.Marshal(&convlog.MsgBody{Text: "hi"})
	require.NoError(t, err)
	e := &convlog.Event{Conv: c.ID[:], Author: author, Seq: seq, Lamport: lamport, TsMs: ts,
		Kind: convlog.KindMsg, Body: body}
	require.NoError(t, convlog.Sign(e, sign))
	raw, err := convlog.Encode(e)
	require.NoError(t, err)
	return raw
}

func TestForcedEventsDoNotCount(t *testing.T) {
	alice, bob, mallory := newAccount(t), newAccount(t), newAccount(t)
	log := newLog(t, alice)
	c := convlog.DM(alice.id, bob.id)

	_, _, err := log.AppendMessage(c, "real", 0, "", convlog.EventID{}, convlog.EventID{})
	require.NoError(t, err)

	// a body signed by Mallory but claiming Alice: the signature does not verify
	mallorySign := func(b []byte) ([]byte, error) { return ed25519.Sign(mallory.priv, b), nil }
	forged := rawEvent(t, c, alice.pub, 2, 2, time.Now().UnixMilli(), mallorySign)
	_, _, err = log.Ingest(c, forged)
	require.Error(t, err, "a forged author must be refused")

	// a valid event from a stranger: signed, but not a participant of this direct chat
	stranger := rawEvent(t, c, mallory.pub, 1, 1, time.Now().UnixMilli(), mallorySign)
	_, _, err = log.Ingest(c, stranger)
	require.Error(t, err, "a stranger's event must not enter the direct chat")

	items := achieve.FromLog(log, achieve.Options{Self: alice.id.String()})
	byID := map[string]achieve.Item{}
	for _, it := range items {
		byID[it.ID] = it
	}
	require.Equal(t, 1, byID[achieve.IDMessages1000].Progress)
}

func TestRecomputeFromScratchIsTheSame(t *testing.T) {
	alice, bob := newAccount(t), newAccount(t)
	log := newLog(t, alice)
	c := convlog.DM(alice.id, bob.id)
	for i := 0; i < 5; i++ {
		_, _, err := log.AppendMessage(c, "hello", 0, "", convlog.EventID{}, convlog.EventID{})
		require.NoError(t, err)
	}
	_, _, err := log.AppendMessage(c, convlog.CallInvitePrefix+"call_x/coord", 0, "", convlog.EventID{}, convlog.EventID{})
	require.NoError(t, err)

	first := achieve.FromLog(log, achieve.Options{Self: alice.id.String()})
	second := achieve.FromLog(log, achieve.Options{Self: alice.id.String()})
	require.Equal(t, first, second)
	for _, it := range first {
		if it.ID == achieve.IDMessages1000 {
			require.Equal(t, 5, it.Progress, "a recompute does not double the count")
		}
	}
}
