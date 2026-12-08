package convlog

import (
	"bytes"
	"errors"
	"strconv"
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

// A member's second record within ten minutes of its first is refused at every replica, and the first
// stays; the replicas agree whatever order records come in (member-profile.md §2).
func TestMemberProfileSecondWithinTenMinutesIsRefusedEverywhere(t *testing.T) {
	g := newMetaGroup(t, "member")
	first, _, _ := g.logs[1].AppendMemberProfile(g.c, "Первое", nil, nil)
	g.spread(first)
	second, _, _ := g.logs[1].AppendMemberProfile(g.c, "Второе", nil, nil)
	g.spread(second)
	for i, l := range g.logs {
		if p, _ := l.MemberProfile(g.c, g.who[1].id); p.Name != "Первое" {
			t.Errorf("replica %d shows %q, want the first one (the second is within ten minutes)", i, p.Name)
		}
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
	noEnd := &ContactPermit{Key: make([]byte, 32), Group: "meta", Until: 0}
	if _, _, err := l.AppendMemberProfile(g.c, "a", nil, noEnd); !errors.Is(err, ErrBadBody) {
		t.Errorf("a permit without an end: %v, want ErrBadBody", err)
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

// An author's profile records stop at a thousand in a group: the one after them is refused everywhere, and the
// last accepted one stays (member-profile.md §2).
func TestMemberProfileRecordsStopAtAThousandPerAuthor(t *testing.T) {
	g := newMetaGroup(t, "member")
	base := time.Unix(1_800_000_000, 0)
	for i := 0; i < MaxMemberProfilesPerAuthor+1; i++ {
		at := base.Add(time.Duration(i) * 11 * time.Minute)
		for _, l := range g.logs {
			l.SetClock(func() time.Time { return at }) // every replica reads the same clock: no record is dated ahead of one
		}
		raw, _, err := g.logs[1].AppendMemberProfile(g.c, "n"+strconv.Itoa(i), nil, nil)
		if err != nil && i < MaxMemberProfilesPerAuthor {
			t.Fatalf("record %d: %v", i, err)
		}
		if raw != nil {
			g.spread(raw)
		}
	}
	for i, l := range g.logs {
		if p, _ := l.MemberProfile(g.c, g.who[1].id); p.Name != "n"+strconv.Itoa(MaxMemberProfilesPerAuthor-1) {
			t.Errorf("replica %d shows %q, want the thousandth record", i, p.Name)
		}
	}
}
