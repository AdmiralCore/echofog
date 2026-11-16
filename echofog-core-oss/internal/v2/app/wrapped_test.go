package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The recap of a group from a real log (docs/protocol/v2/wrapped.md).

func wrappedPeriod() string { return time.Unix(1_800_000_000, 0).UTC().Format("2006-01") }

func TestWrappedIsCountedFromTheOwnLogAndMarksOnlyMine(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := alice.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "привет"}); err != nil {
			t.Fatal(err)
		}
		w.drain()
	}
	if _, err := bob.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "и вам"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	ra, err := alice.app.ChatWrapped(id, wrappedPeriod(), false)
	if err != nil {
		t.Fatal(err)
	}
	rb, _ := bob.app.ChatWrapped(id, wrappedPeriod(), false)
	if ra.Chatty.Value != 3 || !ra.Chatty.Mine || rb.Chatty.Value != 3 || rb.Chatty.Mine {
		t.Fatalf("the same log, the same winner, and only the winner's own device says it is mine: alice %+v bob %+v", ra.Chatty, rb.Chatty)
	}
	if ra.Messages < 4 {
		t.Fatalf("messages counted: %d", ra.Messages)
	}
	hid, _ := alice.app.ChatWrapped(id, wrappedPeriod(), true)
	if hid.Chatty.Mine || hid.Chatty.Value != 1 || !hid.Hidden {
		t.Fatalf("with the switch on, alice is left out and nothing is hers: %+v", hid)
	}
}

func TestWrappedRefusesWhatIsNotAPeriodOrAGroup(t *testing.T) {
	_, ns, id := team(t, 2)
	for _, bad := range []string{"", "2026-13", "yesterday", "2026-3-1"} {
		if _, err := ns[0].app.ChatWrapped(id, bad, false); !errors.Is(err, app.ErrBadPeriod) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if _, err := ns[0].app.ChatWrapped("no-such-group", wrappedPeriod(), false); err == nil {
		t.Fatal("a group this account is not in has no recap")
	}
}

func TestWrappedResultCarriesNoIdentifier(t *testing.T) {
	w, ns, id := team(t, 2)
	if _, err := ns[0].app.ChatSend(context.Background(), gref(id, ""), app.SendReq{Text: "секрет"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	r, _ := ns[0].app.ChatWrapped(id, wrappedPeriod(), false)
	s := strings.ToLower(strings.Join([]string{r.Period, r.Meme.Emoji}, " "))
	for _, bad := range []string{ns[0].nodeHex()[:8], ns[1].nodeHex()[:8], id, "секрет"} {
		if strings.Contains(s, strings.ToLower(bad)) {
			t.Fatalf("the result carries %q", bad)
		}
	}
}
