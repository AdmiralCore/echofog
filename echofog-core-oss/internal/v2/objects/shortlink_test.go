package objects

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestShortLinkRoundTripAndLength(t *testing.T) {
	want := ShortLink{Account: [32]byte{1, 2}, Anchor: [32]byte{3}, Token: [16]byte{4}, Sum: [8]byte{5}}
	// an entry line of the usual size
	want.Node = "noise3://203.0.113.7:443?device=" + strings.Repeat("a", 43) + "&mask=" + strings.Repeat("b", 43)
	text := EncodeShortLink(want)
	if len(text) > 400 {
		t.Fatalf("%d characters", len(text))
	}
	for _, form := range []string{text, WebLink(DefaultJoinPage, text)} {
		got, err := ParseShortLink(form)
		if err != nil {
			t.Fatal(err)
		}
		if got.Account != want.Account || got.Anchor != want.Anchor || got.Token != want.Token || got.Sum != want.Sum ||
			got.Node != want.Node || got.Secret != nil {
			t.Fatalf("%+v", got)
		}
	}
	want.Secret = bytes.Repeat([]byte{7}, 16)
	got, err := ParseShortLink(EncodeShortLink(want))
	if err != nil || !bytes.Equal(got.Secret, want.Secret) {
		t.Fatalf("secret: %v %x", err, got)
	}
}

func TestALongLinkIsNotAShortOne(t *testing.T) {
	if _, err := ParseShortLink("echofog://join?v=2&card=AAAA"); !errors.Is(err, ErrNotShort) {
		t.Fatalf("long: %v", err)
	}
	good := EncodeShortLink(ShortLink{Account: [32]byte{1}, Anchor: [32]byte{2}, Token: [16]byte{3}, Sum: [8]byte{4}})
	for _, bad := range []string{
		good + "&k=" + strings.Repeat("A", 43),
		strings.Replace(good, "&p=", "&q=", 1),
		strings.Replace(good, "&h=", "&h=AA", 1),
		strings.Replace(good, "v=2", "v=3", 1),
		good + "&card=AAAA",
	} {
		if _, err := ParseShortLink(bad); err == nil || errors.Is(err, ErrNotShort) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}
