package objects

import (
	"bytes"
	"strings"
	"testing"
)

// The published join page sits under a path (…/echofog/join/). Its https form is a v2 link like any
// other, while a page behind userinfo or a query is not the join page.
func TestWebFormAcceptsTheJoinPagePath(t *testing.T) {
	card := []byte{0x01}
	link, err := EncodeLink(card, nil)
	if err != nil {
		t.Fatal(err)
	}
	web := WebLink(DefaultJoinPage, link)
	if !strings.HasPrefix(web, "https://"+DefaultJoinPage+"/join/#join?") {
		t.Fatalf("web form %q", web)
	}
	got, err := ParseLink(web)
	if err != nil || !bytes.Equal(got.Card, card) {
		t.Fatalf("ParseLink(%q) = %+v, %v", web, got, err)
	}
	// a page without a path is still accepted
	plain := "https://join.example.org/join/#" + strings.TrimPrefix(link, "echofog://")
	if _, err := ParseLink(plain); err != nil {
		t.Fatalf("ParseLink(%q): %v", plain, err)
	}
	// a userinfo or a query before the marker makes the page ambiguous
	for _, bad := range []string{
		"https://user@example.org/join/#" + strings.TrimPrefix(link, "echofog://"),
		"https://example.org/?x=1/join/#" + strings.TrimPrefix(link, "echofog://"),
	} {
		if _, err := ParseLink(bad); err == nil {
			t.Fatalf("ParseLink(%q) accepted an ambiguous page", bad)
		}
	}
}

// The exit access generation travels in the link, not in the public card, and is an exact 16-byte
// bearer value; a link without one is generation 0.
func TestLinkCarriesTheExitGeneration(t *testing.T) {
	card := []byte{0x01}
	gen := bytes.Repeat([]byte{0xab}, ExitEpochLen)
	link, err := EncodeLinkEpoch(card, nil, gen)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(link, "&e=") {
		t.Fatalf("the link has no generation: %q", link)
	}
	got, err := ParseLink(link)
	if err != nil || !bytes.Equal(got.Epoch, gen) {
		t.Fatalf("ParseLink(epoch) = %+v, %v", got, err)
	}
	plain, err := ParseLink(strings.Split(link, "&e=")[0])
	if err != nil || plain.Epoch != nil {
		t.Fatalf("a link without a generation: %+v, %v", plain, err)
	}
	if _, err := EncodeLinkEpoch(card, nil, []byte{1}); err == nil {
		t.Fatal("a short generation was encoded")
	}
	if _, err := ParseLink(link + "&e=" + links64(gen)); err == nil {
		t.Fatal("a link with two generations was accepted")
	}
	if _, err := ParseLink(strings.Replace(link, "&e="+links64(gen), "&e=AA", 1)); err == nil {
		t.Fatal("a malformed generation was accepted")
	}
}

func links64(b []byte) string { return b64.EncodeToString(b) }

// The exit link of the published vectors decodes with its generation, and its https form is the
// same link on the join page.
func TestExitLinkVector(t *testing.T) {
	v := loadVector(t, "link.json")
	exit, ok := v["exit"].(map[string]any)
	if !ok {
		t.Fatal("link.json has no exit link")
	}
	link := exit["link"].(string)
	l, err := ParseLink(link)
	if err != nil || len(l.Epoch) != ExitEpochLen {
		t.Fatalf("ParseLink(exit) = %+v, %v", l, err)
	}
	web := exit["web_form"].(string)
	w, err := ParseLink(web)
	if err != nil || !bytes.Equal(w.Epoch, l.Epoch) || !bytes.Equal(w.Card, l.Card) {
		t.Fatalf("ParseLink(exit web form) = %+v, %v", w, err)
	}
}
