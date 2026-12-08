package app

import (
	"encoding/base64"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func skOf(b byte) string {
	k := make([]byte, 32)
	for i := range k {
		k[i] = b
	}
	return base64.RawURLEncoding.EncodeToString(k)
}

// CALL-SIGN-1: the key of a member is the one of its announcement with the greatest sender timestamp.
func TestSignKeyIsTheNewestAnnouncementNotTheLatestToArrive(t *testing.T) {
	a := &App{}
	g := &gcall{}
	a.noteSign(g, &callWire{SK: skOf(1)}, "aa", 100)
	a.noteSign(g, &callWire{SK: skOf(3)}, "aa", 300)
	a.noteSign(g, &callWire{SK: skOf(2)}, "aa", 200) // an old alive delivered late
	if got := g.sign["aa"].key[0]; got != 3 {
		t.Fatalf("key = %d, want 3: a late old announcement rolled sk back", got)
	}
	// an announcement without sk takes the key away only if it is newer (the member was restarted as an older build)
	a.noteSign(g, &callWire{}, "aa", 100)
	if _, ok := g.sign["aa"]; !ok {
		t.Fatal("an old announcement without sk removed a newer key")
	}
	a.noteSign(g, &callWire{}, "aa", 400)
	if _, ok := g.sign["aa"]; ok {
		t.Fatal("a newer announcement without sk left the key")
	}
}

func TestSignIgnoresMalformedKeysAndBoundsTheBook(t *testing.T) {
	a := &App{}
	g := &gcall{}
	for _, sk := range []string{skOf(1)[:42], skOf(1) + "A", strings.Repeat("!", 43), strings.Repeat("A", 43)[:0]} {
		a.noteSign(g, &callWire{SK: sk}, "bb", 10)
	}
	if len(g.sign) != 0 {
		t.Fatalf("a malformed announcement left %d keys", len(g.sign))
	}
	for i := 0; i < maxSignKeys+50; i++ {
		a.noteSign(g, &callWire{SK: skOf(1)}, strings.Repeat("a", 4)+string(rune('A'+i%26))+strings.Repeat("b", i/26), 10)
	}
	if len(g.sign) == 0 || len(g.sign) > maxSignKeys {
		t.Fatalf("%d keys held, the bound is %d", len(g.sign), maxSignKeys)
	}
}

// A member that leaves the call takes its key with it: the key of a call member is not kept for a call it left.
func TestSignKeysAreForgottenWhenTheMemberLeaves(t *testing.T) {
	a := &App{}
	g := &gcall{in: map[string]int64{"aa": 1}}
	a.noteSign(g, &callWire{SK: skOf(1)}, "aa", 1)
	if _, ok := g.sign["aa"]; !ok {
		t.Fatal("the key was not kept in the first place")
	}
	a.forgetSign(g, "aa")
	if _, ok := g.sign["aa"]; ok {
		t.Fatal("a member that left kept its key")
	}
}

// call-events.md §1: sk is a registry member, read by its exact key (Go would read `Sk` and `SK` as sk).
func TestSignMemberIsInTheRegistryAndReadByExactKey(t *testing.T) {
	good := `fogcall2:{"v":1,"k":"alive","g":"g","c":"call_x","o":"` + strings.Repeat("a", 64) + `","sk":"` + skOf(7) + `"}`
	w, _, ok := parseCallWire(builtinEvents, good)
	if !ok || w.SK != skOf(7) {
		t.Fatalf("parse = %+v, %v", w, ok)
	}
	for _, bad := range []string{strings.Replace(good, `"sk"`, `"Sk"`, 1), strings.Replace(good, `"sk"`, `"SK"`, 1)} {
		if _, _, ok := parseCallWire(builtinEvents, bad); ok {
			t.Fatalf("a member under another spelling was read: %s", bad)
		}
	}
	// the whole announcement stays under the 1024 bytes of call-events.md §1 with every optional member of an alive
	full := `fogcall2:{"v":1,"k":"alive","g":"` + strings.Repeat("g", 64) + `","r":"` + strings.Repeat("r", 64) + `","c":"` + strings.Repeat("c", 128) +
		`","o":"` + strings.Repeat("a", 64) + `","d":"` + strings.Repeat("b", 64) + `","f":"` + strings.Repeat("f", 64) + `","dv":1,"sl":"` +
		strings.Repeat("s", 32) + `","wv":1,"wk":"` + wkOf(1) + `","sk":"` + skOf(1) + `"}`
	if len(full) > 1024 {
		t.Fatalf("an alive with every member is %d bytes", len(full))
	}
}

// The books may hold two calls under one id (a member of the group announces a known id in another room): the key of a
// member is found whichever the app looks at first, so that a second call can neither hide it (which would make the member
// "unknown" and let a coordinator's word stand) nor replace it.
func TestSignKeyOfIsNotShadowedByTheSameCallIdInAnotherRoom(t *testing.T) {
	a := &App{}
	real := &gcall{GroupCallInfo: GroupCallInfo{CallID: "call_x", Room: "room"}}
	fake := &gcall{GroupCallInfo: GroupCallInfo{CallID: "call_x", Room: "room2"}}
	a.noteSign(real, &callWire{SK: skOf(5)}, "bob", 100)
	a.noteSign(fake, &callWire{SK: skOf(9)}, "mallory", 100)
	a.noteSign(fake, &callWire{SK: skOf(8)}, "bob", 50) // an older word about bob from the same sender's account: bob's own is newer
	a.gc.m = map[string]*gcall{"g/room": real, "g/room2": fake}
	for i := 0; i < 200; i++ {
		if k, ok := a.SignKeyOf("call_x", "bob"); !ok || k[0] != 5 {
			t.Fatalf("round %d: bob's key = %x, %v", i, k, ok)
		}
		if k, ok := a.SignKeyOf("call_x", "mallory"); !ok || k[0] != 9 {
			t.Fatalf("round %d: mallory's key = %x, %v", i, k, ok)
		}
	}
}

// An announcement without sk that carries the same timestamp as the one that brought the key does not take it away.
func TestSignKeyIsNotRemovedByAnAnnouncementOfTheSameTime(t *testing.T) {
	a := &App{}
	g := &gcall{}
	a.noteSign(g, &callWire{SK: skOf(1)}, "aa", 100)
	a.noteSign(g, &callWire{}, "aa", 100)
	if _, ok := g.sign["aa"]; !ok {
		t.Fatal("an announcement of the same time removed the key")
	}
}

// A flood of announcements, or a member that changes its key in every one, makes a few rechecks a second for the call and
// not one for each; the check held back still runs.
func TestSignRecheckIsSpacedOutAndNeverLost(t *testing.T) {
	a := &App{}
	var n atomic.Int64
	a.SetSignListener(func(string) { n.Add(1) })
	for i := 0; i < 500; i++ {
		a.signChanged("call_x")
	}
	if got := n.Load(); got > 2 {
		t.Fatalf("%d rechecks for 500 announcements at once", got)
	}
	time.Sleep(2 * signRecheckEvery)
	if got := n.Load(); got < 2 || got > 3 {
		t.Fatalf("%d rechecks after the interval, want the first one and the one held back", got)
	}
}
