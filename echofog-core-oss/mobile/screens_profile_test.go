package mobile

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

type memberView struct {
	PeerID        string `json:"peerId"`
	Name          string `json:"name"`
	Avatar        string `json:"avatar"`
	CanAddContact bool   `json:"canAddContact"`
}

// hostCall calls a screen name on the node that stands for the computer.
func hostCall[T any](t *testing.T, host *instance, name string, args ...any) T {
	t.Helper()
	if args == nil {
		args = []any{}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := host.methods.Call(ctx, name, raw)
	if err != nil {
		t.Fatalf("%s on the computer: %v", name, err)
	}
	var out T
	if err := json.Unmarshal(res, &out); err != nil {
		t.Fatalf("%s on the computer answered %q: %v", name, res, err)
	}
	return out
}

// The name and the picture the phone's screens save reach the people of a common space; the setting that lets them add this account, and the adding itself, work from the phone.
func TestTheNameOfThePhoneReachesTheSpace(t *testing.T) {
	host, line := entryHost(t)
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	self := call(t, "self", "{}")["node"].(string)
	id := host.account.NodeID()
	computer := hex.EncodeToString(id[:])
	// the two are contacts before the space: the message that asks to be let in has a way to go
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	theirs, err := host.app.ContactLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	must[any](t, "AddContactByKey", theirs.URL, "Дом")
	var own string
	eventually(t, "the phone has a contact link", func() bool {
		own, _ = must[map[string]any](t, "GetAccessStatus")["link"].(string)
		return own != ""
	})
	if _, err := host.app.AddByLink(ctx, own); err != nil {
		t.Fatal(err)
	}
	g := hostCall[groupView](t, host, "CreateGroup", "Двор", "", "group")
	invite := hostCall[string](t, host, "GetGroupInvite", g.ID)
	eventually(t, "the phone joins", func() bool {
		_, err := page[any](t, "JoinGroup", invite)
		return err == nil
	})
	member := func(list []memberView, node string) memberView {
		i := slices.IndexFunc(list, func(m memberView) bool { return m.PeerID == node })
		if i < 0 {
			return memberView{}
		}
		return list[i]
	}
	eventually(t, "both are members on both sides", func() bool {
		p, err := page[[]memberView](t, "ListGroupMembers", g.ID)
		return err == nil && len(p) == 2 && len(hostCall[[]memberView](t, host, "ListGroupMembers", g.ID)) == 2
	})

	picture := base64.StdEncoding.EncodeToString(append([]byte{0xff, 0xd8, 0xff, 0xe0}, make([]byte, 60)...))
	must[any](t, "SetAllowContactFromSpaces", true)
	if !must[bool](t, "AllowContactFromSpaces") {
		t.Fatal("the setting is not kept")
	}
	must[any](t, "SetOwnProfile", "Имя телефона", picture)
	eventually(t, "the computer sees the name and the picture of the phone", func() bool {
		m := member(hostCall[[]memberView](t, host, "ListGroupMembers", g.ID), self)
		return m.Name == "Имя телефона" && m.Avatar != "" && m.CanAddContact
	})

	hostCall[any](t, host, "SetAllowContactFromSpaces", true)
	hostCall[any](t, host, "SetOwnProfile", "Имя компьютера", "")
	must[any](t, "DeleteContact", computer)
	eventually(t, "the computer may be added from the space", func() bool {
		m := member(must[[]memberView](t, "ListGroupMembers", g.ID), computer)
		return m.Name == "Имя компьютера" && m.CanAddContact
	})
	must[any](t, "AddContactFromSpace", g.ID, computer)
	if got := must[[]contactView](t, "GetContacts"); !slices.ContainsFunc(got, func(c contactView) bool { return c.PeerID == computer }) {
		t.Fatalf("contacts = %+v", got)
	}
}
