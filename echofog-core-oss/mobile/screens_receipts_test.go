package mobile

import (
	"context"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// pairForReceipts starts the phone, joins it to the host and makes the two contacts.
func pairForReceipts(t *testing.T) (host *instance, hostHex, self string, cb *appCallbacks) {
	t.Helper()
	host, line := entryHost(t)
	cb = newAppCallbacks()
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	t.Cleanup(func() { _ = Stop() })
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	self = call(t, "self", "{}")["node"].(string)
	var own string
	eventually(t, "the phone has a contact link", func() bool {
		st := must[map[string]any](t, "GetAccessStatus")
		own, _ = st["link"].(string)
		return strings.HasPrefix(own, "echofog://")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	theirs, err := host.app.ContactLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := host.account.NodeID()
	hostHex = hex.EncodeToString(n[:])
	must[any](t, "AddContactByKey", theirs.URL, "Хозяин")
	if _, err := host.app.AddByLink(ctx, own); err != nil {
		t.Fatal(err)
	}
	return host, hostHex, self, cb
}

// What the phone wrote and the other side read: the phone's screens are told "read" by message:state.
func TestThePhoneIsToldThatItsMessageWasRead(t *testing.T) {
	host, hostHex, self, cb := pairForReceipts(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	theirs := app.ChatRef{Kind: app.KindDM, ID: self}
	sent := must[msgView](t, "ChatSend", map[string]string{"kind": "dm", "id": hostHex}, map[string]string{"text": "с телефона"})
	var there string
	eventually(t, "the message arrives", func() bool {
		p, err := host.app.ChatHistory(ctx, theirs, "", 20)
		if err != nil {
			return false
		}
		for _, m := range p.Messages {
			if m.Text == "с телефона" && !m.Mine {
				there = m.ID
				return true
			}
		}
		return false
	})
	if err := host.app.ChatMarkRead(ctx, theirs, there); err != nil {
		t.Fatal(err)
	}
	want := messageStateEvent(sent.ID, app.StateRead)
	eventually(t, "the phone's screens are told it was read", func() bool { return slices.Contains(cb.all(), want) })
}

// The setting of the window, under the same names: with it off the phone's reading is not told to the author.
func TestThePhoneSendsNoReadMarkWhenTurnedOff(t *testing.T) {
	host, hostHex, self, _ := pairForReceipts(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	phone := map[string]string{"kind": "dm", "id": hostHex}
	theirs := app.ChatRef{Kind: app.KindDM, ID: self}

	if !must[bool](t, "GetReadReceipts") {
		t.Fatal("read receipts are on unless turned off")
	}
	// the other side writes, the phone reads; the answer is the state the author then has for the message
	readOnThePhone := func(text string) (state func() string) {
		m, err := host.app.ChatSend(ctx, theirs, app.SendReq{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		var here string
		eventually(t, "the phone has "+text, func() bool {
			for _, x := range must[pageView](t, "ChatHistory", phone, "", 50).Messages {
				if x.Text == text && !x.Mine {
					here = x.ID
					return true
				}
			}
			return false
		})
		state = func() string {
			p, err := host.app.ChatHistory(ctx, theirs, "", 50)
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range p.Messages {
				if x.ID == m.ID {
					return x.State
				}
			}
			return ""
		}
		eventually(t, text+" is delivered", func() bool { return state() == app.StateDelivered })
		must[any](t, "ChatMarkRead", phone, here)
		return state
	}

	// with the setting on the mark does arrive: what is waited for below would be seen
	first := readOnThePhone("первое")
	eventually(t, "the author learns the first was read", func() bool { return first() == app.StateRead })

	must[any](t, "SetReadReceipts", false)
	if must[bool](t, "GetReadReceipts") {
		t.Fatal("the setting was not kept")
	}
	second := readOnThePhone("второе")
	// longer than the pause between two receipts (2 s), so a mark that is on its way has arrived
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if s := second(); s != app.StateDelivered {
			t.Fatalf("with read receipts off the author sees %q, want delivered", s)
		}
	}
}
