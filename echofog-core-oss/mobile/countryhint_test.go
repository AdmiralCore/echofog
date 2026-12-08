package mobile

import "testing"

// The phone tells the node where its telephony says it is: a source below the person's own choice.
func TestTheCountryHintOfThePhoneReachesTheRunningNode(t *testing.T) {
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	SetCountryHint("UA")
	if cc, src := cur.rt.OwnCountry(); cc != "UA" || src != "hint" {
		t.Fatalf("country %q from %q", cc, src)
	}
	if err := cur.setCountry("pl"); err != nil {
		t.Fatal(err)
	}
	if cc, src := cur.rt.OwnCountry(); cc != "PL" || src != "set" {
		t.Fatalf("the person's choice: %q from %q", cc, src)
	}
}
