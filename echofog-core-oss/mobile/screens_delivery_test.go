package mobile

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// pairForDelivery starts the phone, joins it to the host and makes the two contacts.
func pairForDelivery(t *testing.T) (host *instance, hostHex, self string) {
	t.Helper()
	host, line := entryHost(t)
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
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
	return host, hostHex, self
}

// What the other side writes to the phone is confirmed back to it: its messages get "delivered".
func TestThePhoneConfirmsWhatItGets(t *testing.T) {
	host, hostHex, self := pairForDelivery(t)
	phone := map[string]string{"kind": "dm", "id": hostHex}
	theirs := app.ChatRef{Kind: app.KindDM, ID: self}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	hostStates := func() (out []string) {
		p, err := host.app.ChatHistory(ctx, theirs, "", 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range p.Messages {
			if m.Mine {
				out = append(out, m.State)
			}
		}
		return out
	}
	allDelivered := func(n int) bool {
		s := hostStates()
		if len(s) != n {
			return false
		}
		for _, v := range s {
			if v != app.StateDelivered {
				return false
			}
		}
		return true
	}
	say := func(i int) {
		if _, err := host.app.ChatSend(ctx, theirs, app.SendReq{Text: fmt.Sprintf("с ПК %d", i)}); err != nil {
			t.Fatal(err)
		}
	}

	say(1)
	eventually(t, "the first is delivered", func() bool { return allDelivered(1) })
	must[msgView](t, "ChatSend", phone, map[string]string{"text": "с телефона"})
	say(2)
	say(3)
	eventually(t, "the next ones are delivered", func() bool { return allDelivered(3) })
}

// What the phone wrote and the other side took: the phone's screens are told "delivered" by message:state.
func TestThePhoneIsToldThatItsMessageArrived(t *testing.T) {
	_, hostHex, _, cb := pairForReceipts(t)
	sent := must[msgView](t, "ChatSend", map[string]string{"kind": "dm", "id": hostHex}, map[string]string{"text": "с телефона"})
	eventually(t, "the phone's screens are told it arrived, and by whom", func() bool { return toldState(cb, hostHex, sent.ID, app.StateDelivered) })
}

// toldState reports whether the screens got the desktop's message:state with these fields.
func toldState(cb *appCallbacks, peer, id, state string) bool {
	return slices.ContainsFunc(cb.all(), func(j string) bool {
		var e struct {
			Event string                `json:"event"`
			Data  v2api.MessageStateDTO `json:"data"`
		}
		return json.Unmarshal([]byte(j), &e) == nil && e.Event == "message:state" &&
			e.Data.PeerID == peer && e.Data.ID == id && e.Data.State == state
	})
}

// The desktop's window learns that its message arrived from the backend's message:state, not by reading the chat
// again. The phone confirmed all along; the other side's window was never told.
func TestTheBackendTellsTheDesktopOfDelivery(t *testing.T) {
	host, _, self := pairForDelivery(t)
	var mu sync.Mutex
	told := map[string]string{}
	backend := v2api.NewMsgBackend(host.app)
	backend.OnMessageState(func(e v2api.MessageStateDTO) {
		mu.Lock()
		defer mu.Unlock()
		told[e.ID] = e.State
	})
	defer backend.OnMessageState(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	m, err := host.app.ChatSend(ctx, app.ChatRef{Kind: app.KindDM, ID: self}, app.SendReq{Text: "с ПК"})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the window of the sender is told of the delivery", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return told[m.ID] == app.StateDelivered
	})
}
