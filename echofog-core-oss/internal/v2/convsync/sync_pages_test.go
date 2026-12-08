package convsync

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// A comparison of a space whose history is longer than one message of chat/2 (SYNC-PAGES-1).

type journal struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (j *journal) Write(p []byte) (int, error) { j.mu.Lock(); defer j.mu.Unlock(); return j.b.Write(p) }
func (j *journal) String() string              { j.mu.Lock(); defer j.mu.Unlock(); return j.b.String() }

// warnings are the lines of level WARN that hold every one of the parts.
func (j *journal) warnings(parts ...string) []string {
	var out []string
lines:
	for _, line := range strings.Split(j.String(), "\n") {
		if !strings.Contains(line, "level=WARN") {
			continue
		}
		for _, p := range parts {
			if !strings.Contains(line, p) {
				continue lines
			}
		}
		out = append(out, line)
	}
	return out
}

func journalOf(t *testing.T) *journal {
	j := &journal{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(j, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return j
}

// absent are members of the space that have a log and no device in the chat world.
func absent(t *testing.T, accts []acct, founder types.PeerID, now func() time.Time, members func() [][32]byte) []*Engine {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sk := secret.New(key)
	st, err := store.Open(store.Options{Dir: filepath.Join(t.TempDir(), "v2"), Key: sk})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := store.NewIDs(sk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ids.Close(); _ = st.Close(); sk.Destroy() })
	nw := &netw{engines: map[[32]byte]*Engine{}, pubs: map[[32]byte][32]byte{}, sentBy: map[[32]byte]int{}}
	group := convlog.Group("g1")
	var out []*Engine
	for i, a := range accts {
		a := a
		e, err := New(Config{
			Pub: a.pub, Sign: func(b []byte) ([]byte, error) { return ed25519.Sign(a.priv, b), nil },
			Store: st.Store(fmt.Sprintf("v2/convlog/%d", i)), IDs: ids, Rules: rules{founder: founder},
			Net: port{nw, a.node}, Dir: nw, Now: now,
			Groups:  func(id convlog.ConvID) (convlog.Conv, bool) { return group, id == group.ID },
			Members: func(convlog.Conv) [][32]byte { return members() },
		})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

// space is a group of five: a, who holds everything, b, who lags, and three more.
type space struct {
	w     *chatWorld
	ps    []*chatPeer
	a, b  *chatPeer
	more  []*Engine
	group convlog.Conv
}

func newSpace(t *testing.T) *space {
	t.Helper()
	accts := []acct{newAcct(t), newAcct(t), newAcct(t)}
	w, ps := newChatWorld(t, 2, accts[0].pub, accts[1].pub, accts[2].pub)
	s := &space{w: w, ps: ps, a: ps[0], b: ps[1], group: convlog.Group("g1")}
	all := [][32]byte{s.a.pub, s.b.pub, accts[0].pub, accts[1].pub, accts[2].pub}
	s.more = absent(t, accts, types.PeerPubKeyToID(types.PeerPublicKey(s.a.pub)), w.clock.Now, func() [][32]byte { return all })
	body := &convlog.MemberBody{Action: convlog.MemberRoster}
	for i, pub := range all {
		role := "member"
		if i == 0 {
			role = "owner"
		}
		body.Roster = append(body.Roster, &convlog.RosterEntry{Member: bytes.Clone(pub[:]), Role: role})
	}
	raw, err := proto.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	roster, _, err := s.a.eng.Log().AppendKept(s.group, convlog.Draft{Kind: convlog.KindMember, Body: raw})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range append([]*Engine{s.b.eng}, s.more...) {
		e.Log().ImportHistory(s.group, [][]byte{roster})
	}
	return s
}

// catchUp lets b compare its log with a's and runs the outboxes for a minute of the world's clock.
func (s *space) catchUp(t *testing.T) bool {
	t.Helper()
	if err := s.b.eng.Compare(context.Background(), s.group, s.a.pub); err != nil {
		t.Fatal(err)
	}
	for start := s.w.clock.Now(); s.w.clock.Now().Sub(start) <= time.Minute; s.w.clock.Add(3 * time.Second) {
		for _, p := range s.ps {
			if err := p.svc.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		if bytes.Equal(s.a.eng.Log().Digest(s.group), s.b.eng.Log().Digest(s.group)) {
			return true
		}
	}
	return false
}

func jpegOf(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	copy(b, []byte{0xFF, 0xD8, 0xFF})
	return b
}

func TestALaggingMemberCatchesUpASpaceLongerThanAMessage(t *testing.T) {
	s := newSpace(t)
	var members []types.PeerID
	for i, e := range append([]*Engine{s.a.eng, s.b.eng}, s.more...) {
		raw, _, err := e.Log().AppendMemberProfile(s.group, fmt.Sprintf("member %d", i), jpegOf(convlog.MaxMemberAvatar), nil)
		if err != nil {
			t.Fatal(err)
		}
		if e != s.a.eng {
			s.a.eng.Log().ImportHistory(s.group, [][]byte{raw})
		}
		members = append(members, e.Log().Self())
	}
	look := make([]byte, convlog.MaxGroupLookJSON)
	_, _ = rand.Read(look)
	if _, _, err := s.a.eng.Log().AppendGroupLook(s.group, look, nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "two", "three"} {
		if _, _, err := s.a.eng.Log().AppendChannel(s.group, convlog.ChannelSpec{ID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}

	ok := s.catchUp(t)
	l := s.b.eng.Log()
	profiles := 0
	for _, m := range members {
		if p, has := l.MemberProfile(s.group, m); has && len(p.Avatar) == convlog.MaxMemberAvatar {
			profiles++
		}
	}
	g, hasLook := l.GroupLook(s.group)
	if !ok || profiles != 5 || !hasLook || !bytes.Equal(g.Preset, look) || len(l.Channels(s.group)) != 3 {
		t.Fatalf("after a minute: caught up %v, profiles %d of 5, look %v, channels %d of 3", ok, profiles, hasLook, len(l.Channels(s.group)))
	}
}

// Whatever may be written here also arrives by a comparison: the limit of writing is the room of a
// page.
func TestTheLargestEventThatMayBeWrittenIsCarried(t *testing.T) {
	s := newSpace(t)
	var largest int
	var id convlog.EventID
	for n := chatpb.Buckets[len(chatpb.Buckets)-1]; n > 0; n-- {
		_, got, err := s.a.eng.Log().Append(s.group, convlog.Draft{Kind: 99, Body: make([]byte, n)})
		if err == nil {
			largest, id = n, got
			break
		}
		if !errors.Is(err, convlog.ErrTooBig) {
			t.Fatalf("a body of %d bytes: %v", n, err)
		}
	}
	if largest < chatpb.Buckets[len(chatpb.Buckets)-1]-600 {
		t.Fatalf("the largest body that may be written is %d bytes", largest)
	}
	if s.a.eng.Log().Oversize() == 0 {
		t.Fatal("the refused events are not counted")
	}
	if !s.catchUp(t) || len(s.b.eng.Stubs(s.group)) != 1 || s.b.eng.Stubs(s.group)[0].ID != id {
		t.Fatalf("the largest event did not arrive: %d stubs", len(s.b.eng.Stubs(s.group)))
	}
}

// An event an older build wrote that fits no message is named in the journal and counted, and does
// not hold back the rest.
func TestAnEventThatFitsNoMessageIsReported(t *testing.T) {
	s := newSpace(t)
	old := s.more[0]
	old.Log().SetSizeLimits(nil, nil)
	big, _, err := old.Log().Append(s.group, convlog.Draft{Kind: 99, Body: make([]byte, 60000)})
	if err != nil {
		t.Fatal(err)
	}
	if n := s.a.eng.Log().ImportHistory(s.group, [][]byte{big}); n != 1 {
		t.Fatalf("a took %d events", n)
	}
	if _, _, err := s.a.eng.Log().AppendChannel(s.group, convlog.ChannelSpec{ID: "one", Name: "one"}); err != nil {
		t.Fatal(err)
	}
	j := journalOf(t)
	s.catchUp(t)
	if len(s.b.eng.Log().Channels(s.group)) != 1 {
		t.Fatal("the rest of the history did not arrive")
	}
	if len(j.warnings("event_kind=99", fmt.Sprintf("bytes=%d", len(big)))) == 0 {
		t.Fatalf("no line about the event of %d bytes:\n%s", len(big), j.String())
	}
	if s.a.eng.Log().Oversize() == 0 {
		t.Fatal("it is not counted")
	}
}

// A message the transport does not take leaves a line: what it was, its size, why, and to whom.
func TestAMessageThatCannotBeSentIsReported(t *testing.T) {
	c := newCluster(t, 2, 2)
	c.rosterOf(2, nil)
	j := journalOf(t)
	c.n.cut = func(_, _ [32]byte) bool { return true }
	a, b := c.members[0], c.members[1]
	to := "node=" + hex.EncodeToString(b.a.node[:4])
	want := func(kind string) {
		t.Helper()
		if len(j.warnings("kind="+kind+" ", "bytes=", "unreachable", to)) == 0 {
			t.Errorf("no line about a %s that was not sent:\n%s", kind, j.String())
		}
	}
	if err := a.e.Compare(context.Background(), c.group, b.a.pub); err != nil {
		t.Fatal(err)
	}
	want("want")
	want("hello")
	raw, _, err := a.e.Log().AppendMessage(c.group, "unheard", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	_ = a.e.Publish(context.Background(), c.group, raw)
	want("event")
	// the answer to a comparison: b asks, a cannot answer
	ask, err := convlog.EncodeSync(b.e.Log().Want(c.group))
	if err != nil {
		t.Fatal(err)
	}
	a.e.Receive(context.Background(), b.a.node, &chatpb.PersonalMessageProto{ConvSync: ask})
	want("events")
}
