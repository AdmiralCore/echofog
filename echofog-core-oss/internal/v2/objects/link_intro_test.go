package objects

import (
	"bytes"
	"strings"
	"testing"
)

func TestLinkCarriesAnIntro(t *testing.T) {
	card, secret, epoch := []byte{0x01}, bytes.Repeat([]byte{2}, 16), bytes.Repeat([]byte{3}, ExitEpochLen)
	intro := bytes.Repeat([]byte{4}, MaxLinkIntro)
	link, err := EncodeLinkIntro(card, secret, epoch, intro)
	if err != nil {
		t.Fatal(err)
	}
	if i, e := strings.Index(link, "&i="), strings.Index(link, "&e="); i < e || e < 0 {
		t.Fatalf("i does not follow the other parameters: %.80s", link)
	}
	got, err := ParseLink(link)
	if err != nil || !bytes.Equal(got.Intro, intro) || !bytes.Equal(got.Card, card) || !bytes.Equal(got.Epoch, epoch) {
		t.Fatalf("parse: %v", err)
	}
	plain, err := EncodeLink(card, nil)
	if err != nil {
		t.Fatal(err)
	}
	if old, err := ParseLink(plain); err != nil || old.Intro != nil {
		t.Fatalf("a link without i: %v", err)
	}
	if _, err := EncodeLinkIntro(card, nil, nil, bytes.Repeat([]byte{4}, MaxLinkIntro+1)); err == nil {
		t.Error("an intro above the limit was encoded")
	}
	for name, bad := range map[string]string{
		"empty":           plain + "&i=",
		"not base64url":   plain + "&i=a+b/",
		"padded":          plain + "&i=AAE=",
		"twice":           plain + "&i=AAE&i=AAE",
		"above the limit": plain + "&i=" + b64.EncodeToString(bytes.Repeat([]byte{4}, MaxLinkIntro+1)),
		"before s":        plain + "&i=AAE&s=" + b64.EncodeToString(secret),
	} {
		if _, err := ParseLink(bad); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

// A link may name both the intro of its owner and an entry line: the entry line stays last.
func TestLinkCarriesAnIntroAndAnEntryNode(t *testing.T) {
	card, intro := []byte{0x01}, []byte{4, 5, 6}
	link, err := EncodeLinkIntro(card, nil, nil, intro)
	if err != nil {
		t.Fatal(err)
	}
	line := "noise3://203.0.113.7:443?mask=ab&device=cd"
	got, err := ParseLink(WithEntryNode(link, line))
	if err != nil || !bytes.Equal(got.Intro, intro) || got.Node != line {
		t.Fatalf("parse: %v", err)
	}
}
