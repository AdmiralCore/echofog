package convlog

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

// A member writes its own profile; every replica shows it, and the others do not change it.
func TestMemberProfileReachesEveryReplicaAndOnlyTheAuthorWritesIt(t *testing.T) {
	g := newMetaGroup(t, "member", "member")
	raw, _, err := g.logs[1].AppendMemberProfile(g.c, "Аня", nil, nil)
	if err != nil {
		t.Fatalf("a member writes its own profile: %v", err)
	}
	g.spread(raw)
	for i, l := range g.logs {
		p, ok := l.MemberProfile(g.c, g.who[1].id)
		if !ok || p.Name != "Аня" {
			t.Errorf("replica %d shows %v %q for the member, want Аня", i, ok, p.Name)
		}
		if _, ok := l.MemberProfile(g.c, g.who[2].id); ok {
			t.Errorf("replica %d shows a profile for the other member, who wrote none", i)
		}
	}
	// a changed build writes a profile under the other member's name: it is the other member's record only
	body, _ := proto.Marshal(&MemberProfileBody{Name: "подмена"})
	forged, _, err := g.logs[2].AppendKept(g.c, Draft{Kind: KindMemberProfile, Body: body})
	if err != nil || forged == nil {
		t.Fatalf("the stand cannot write the record: %v", err)
	}
	g.spread(forged)
	for i, l := range g.logs {
		if p, _ := l.MemberProfile(g.c, g.who[1].id); p.Name != "Аня" {
			t.Errorf("replica %d: another member's record changed Аня to %q", i, p.Name)
		}
	}
}

// The last record in the order of the log counts, at every replica, whatever order it came in.
func TestMemberProfileLastInTheOrderOfTheLogWins(t *testing.T) {
	g := newMetaGroup(t, "member")
	first, _, _ := g.logs[1].AppendMemberProfile(g.c, "Первое", nil, nil)
	g.spread(first)
	second, _, _ := g.logs[1].AppendMemberProfile(g.c, "Второе", nil, nil)
	g.spread(second)
	for i, l := range g.logs {
		if p, _ := l.MemberProfile(g.c, g.who[1].id); p.Name != "Второе" {
			t.Errorf("replica %d shows %q, want the later one", i, p.Name)
		}
	}
	// a replica that gets the later record first and the earlier one after still shows the later one
	fresh := groupReplica(t, g.who[0], g.rules)
	if err := fresh.Open(g.c); err != nil {
		t.Fatal(err)
	}
	ingestAll(fresh, g.c, [][]byte{second, first})
	if p, _ := fresh.MemberProfile(g.c, g.who[1].id); p.Name != "Второе" {
		t.Errorf("a replica in the other order shows %q, want the later one", p.Name)
	}
}

func TestMemberProfileLimits(t *testing.T) {
	g := newMetaGroup(t, "member")
	l := g.logs[1]
	long := strings.Repeat("я", 65)
	if _, _, err := l.AppendMemberProfile(g.c, long, nil, nil); !errors.Is(err, ErrBadBody) {
		t.Errorf("a 65-character name: %v, want ErrBadBody", err)
	}
	if _, _, err := l.AppendMemberProfile(g.c, "имя‮обратное", nil, nil); !errors.Is(err, ErrBadBody) {
		t.Errorf("a bidirectional override in the name: %v, want ErrBadBody", err)
	}
	jpeg := append([]byte{0xFF, 0xD8, 0xFF}, make([]byte, 100)...)
	if _, _, err := l.AppendMemberProfile(g.c, "a", jpeg, nil); err != nil {
		t.Errorf("a small JPEG: %v", err)
	}
	if _, _, err := l.AppendMemberProfile(g.c, "a", bytes.Repeat([]byte{0xFF, 0xD8, 0xFF}, 6000), nil); !errors.Is(err, ErrBadBody) {
		t.Errorf("a picture above 16 KiB: %v, want ErrBadBody", err)
	}
	if _, _, err := l.AppendMemberProfile(g.c, "a", []byte("GIF89a-not-a-picture"), nil); !errors.Is(err, ErrBadBody) {
		t.Errorf("a picture that is not JPEG or WebP: %v, want ErrBadBody", err)
	}
	long8 := &ContactPermit{Key: make([]byte, 32), Group: "meta", Until: time.Now().Add(8 * 24 * time.Hour).Unix()}
	if _, _, err := l.AppendMemberProfile(g.c, "a", nil, long8); !errors.Is(err, ErrBadBody) {
		t.Errorf("a permit longer than 7 days: %v, want ErrBadBody", err)
	}
}

// A permit lets a contact request through only until its end.
func TestContactPermitEndsAtUntil(t *testing.T) {
	now := time.Now().Unix()
	p := &ContactPermit{Key: make([]byte, 32), Group: "meta", Until: now + 3600}
	if !PermitValid(p, now) {
		t.Error("a permit before its end is not valid")
	}
	if PermitValid(p, now+3601) {
		t.Error("a permit after its end is still valid")
	}
	if PermitValid(nil, now) {
		t.Error("no permit is valid")
	}
}
