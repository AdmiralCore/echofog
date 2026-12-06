package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// PHONE-JOIN-LINK-1: a link of either form opens as it comes out of a chat bubble, a terminal or a
// messenger, and each refusal that this device can tell says what it is.
func TestInviteLinkOpensInEveryShapeItIsPasted(t *testing.T) {
	for _, form := range []string{"echofog-group:2:", "echofog-group:3:"} {
		var link string
		var bob *gNode
		if form == "echofog-group:2:" {
			_, ns, id := team(t, 2)
			inv, err := ns[0].app.GroupInviteCreate(context.Background(), id, app.InviteSpec{TTL: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			link, bob = inv.Link, ns[1]
		} else {
			_, ns, id, _ := spaceTeam(t, 2)
			inv, err := ns[0].app.GroupInviteCreate(context.Background(), id, app.InviteSpec{TTL: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			link, bob = inv.Link, ns[1]
		}
		if !strings.HasPrefix(link, form) {
			t.Fatalf("want %s, the link is %.20s", form, link)
		}
		for name, in := range map[string]string{
			"plain":        link,
			"around":       "  \n" + link + " \r\n",
			"line break":   link[:60] + "\r\n" + link[60:],
			"spaces":       link[:60] + " " + link[60:120] + "  " + link[120:],
			"words before": "Приглашение: " + link,
			"words after":  link + " вот ссылка",
			"both":         "Вот: " + link[:70] + "\n" + link[70:] + "\nЖду!",
		} {
			if _, err := bob.app.InspectGroupInvite(in); err != nil {
				t.Errorf("%s %s: %v", form, name, err)
			}
		}
	}
}

func TestInviteRefusalsSayWhatIsWrong(t *testing.T) {
	w, ns, id, fakes := spaceTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{}
	say := func(name string, err error, want error) {
		t.Helper()
		if !errors.Is(err, want) || !errors.Is(err, app.ErrInvite) {
			t.Errorf("%s: %v, want %v", name, err, want)
			return
		}
		texts[name] = app.UserMessage(err)
	}
	_, err = bob.app.InspectGroupInvite(inv.Link[:len(inv.Link)-40]) // cut short
	say("cut", err, app.ErrInviteBroken)
	_, err = bob.app.InspectGroupInvite("echofog-group:2:не ссылка")
	say("junk", err, app.ErrInviteBroken)
	_, err = bob.app.JoinGroup(ctx, "echofog://group/xyz")
	say("other form", err, app.ErrInviteBroken)
	fakes[1].addErr = objects.ErrLifetime
	_, err = bob.app.JoinGroup(ctx, inv.Link)
	say("clock", err, app.ErrInviteClock)
	fakes[1].addErr = errors.New("node: the card is not the reach card of this member")
	_, err = bob.app.JoinGroup(ctx, inv.Link)
	say("way", err, app.ErrInviteWay)
	fakes[1].addErr = nil
	w.clk.off.Add(int64(2 * time.Hour))
	_, err = bob.app.InspectGroupInvite(inv.Link)
	say("expired inspect", err, app.ErrInviteExpired)
	_, err = bob.app.JoinGroup(ctx, inv.Link)
	say("expired join", err, app.ErrInviteExpired)
	seen := map[string]string{}
	for _, k := range []string{"cut", "clock", "way", "expired inspect"} {
		if prev, dup := seen[texts[k]]; dup {
			t.Errorf("%s and %s say the same: %q", k, prev, texts[k])
		}
		seen[texts[k]] = k
		if texts[k] == "" || strings.Contains(texts[k], "echofog-group") {
			t.Errorf("%s: text %q", k, texts[k])
		}
	}
}
