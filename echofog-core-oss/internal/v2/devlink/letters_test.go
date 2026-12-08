package devlink

import (
	"bytes"
	"errors"
	"math/rand"
	"testing"
	"time"
)

func TestABlobCrossesAsLettersInAnyOrder(t *testing.T) {
	blob := make([]byte, 20_000)
	rand.New(rand.NewSource(1)).Read(blob)
	var letters []string
	out := &Outbox{Send: func(s string) error { letters = append(letters, s); return nil }}
	if err := out.Put("name", blob); err != nil {
		t.Fatal(err)
	}
	if len(letters) < 7 {
		t.Fatalf("%d letters for 20 KB", len(letters))
	}
	var in Inbox
	for i := len(letters) - 1; i >= 0; i-- {
		if !in.Take(letters[i]) {
			t.Fatalf("letter %d was not taken", i)
		}
		if _, ok, _ := in.Get("name"); ok != (i == 0) {
			t.Fatalf("the blob is there too early or too late at %d", i)
		}
	}
	got, _, _ := in.Get("name")
	if !bytes.Equal(got, blob) {
		t.Fatal("the blob changed")
	}
	if !in.Take(letters[0]) {
		t.Fatal("a repeated letter is a letter")
	}
}

func TestLettersThatAreNotOursAreLeftAlone(t *testing.T) {
	var in Inbox
	for _, s := range []string{"hello", "fogl1|x|0/1", "fogl1||0/1|AA", "fogl1|x|2/1|AA", "fogl1|x|a/b|AA", "fogl1|x|0/0|AA"} {
		if in.Take(s) {
			t.Fatalf("%q was taken", s)
		}
	}
	if err := (&Outbox{Send: func(string) error { return nil }}).Put("n", make([]byte, MaxBlob+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a huge blob: %v", err)
	}
}

// A whole linking over letters: the main device writes only to the guest it found in the invitation.
func TestALinkingOverLetters(t *testing.T) {
	n, _ := Begin([]byte("device"), t0)
	n.SetGuest(bytes32(7), []byte("the link of the guest node"))
	inv, err := ParseInvitation(n.Invitation().String())
	if err != nil || !bytes.Equal(inv.GuestIntro, []byte("the link of the guest node")) || !bytes.Equal(inv.GuestAccount, bytes32(7)) {
		t.Fatalf("the guest did not survive the QR: %+v %v", inv, err)
	}
	var in Inbox
	out := &Outbox{Send: func(s string) error { in.Take(s); return nil }}
	var reg Registry
	a, err := reg.Scan(n.Invitation().String(), out, t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	code, err := n.Poll(&in, t0.Add(2*time.Second))
	if err != nil || code != a.Code() {
		t.Fatalf("code %q vs %q: %v", code, a.Code(), err)
	}
	n.Matched(true)
	if err := a.Send(out, &Package{Root: bytes.Repeat([]byte{9}, 64), Copy: bytes.Repeat([]byte("c"), 100_000), List: []byte("l")}, true, t0.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	pk, ok, err := n.Receive(&in, t0.Add(4*time.Second))
	if err != nil || !ok || len(pk.Root) != 64 || len(pk.Copy) != 100_000 {
		t.Fatalf("package: %v %v", ok, err)
	}
}

func bytes32(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

// The first blob under a name stays: a later one with the same name (somebody else's answer) does not replace it.
func TestTheFirstBlobUnderANameStays(t *testing.T) {
	var in Inbox
	var first, second []string
	(&Outbox{Send: func(s string) error { first = append(first, s); return nil }}).Put("n", []byte("first"))
	(&Outbox{Send: func(s string) error { second = append(second, s); return nil }}).Put("n", []byte("second"))
	for _, s := range append(first, second...) {
		in.Take(s)
	}
	if got, _, _ := in.Get("n"); string(got) != "first" {
		t.Fatalf("the blob is %q", got)
	}
}
