package mobile

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/pkg/api/v2api"
)

type groupView struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type channelView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// A space through the desktop's names, on the phone alone: made, a channel, a message and a thread in it,
// its roles and its invitation; the window is told of it by signals with no text.
func TestASpaceThroughTheDesktopNames(t *testing.T) {
	_, line := entryHost(t)
	cb := newAppCallbacks()
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	g := must[groupView](t, "CreateGroup", "Тайное место", "", "group")
	if g.ID == "" || g.Title != "Тайное место" {
		t.Fatalf("CreateGroup = %+v", g)
	}
	if got := must[[]groupView](t, "ListGroups"); len(got) != 1 || got[0].ID != g.ID {
		t.Fatalf("ListGroups = %+v", got)
	}
	ref := map[string]string{"kind": "group", "id": g.ID}
	ch := must[channelView](t, "ChatChannelSave", ref, map[string]any{"name": "болталка"})
	if got := must[[]channelView](t, "ChatChannels", ref); !slices.ContainsFunc(got, func(c channelView) bool { return c.ID == ch.ID }) {
		t.Fatalf("ChatChannels = %+v, without %s", got, ch.ID)
	}
	in := map[string]string{"kind": "group", "id": g.ID, "channel": ch.ID}
	root := must[msgView](t, "ChatSend", in, map[string]string{"text": "секретное начало"})
	must[msgView](t, "ChatSend", in, map[string]string{"text": "секретный ответ", "thread": root.ID})
	if p := must[pageView](t, "ChatThread", in, root.ID, "", 20); len(p.Messages) == 0 {
		t.Fatal("ChatThread is empty")
	}
	must[any](t, "ChatThreadTitle", in, root.ID, "ветка")
	must[any](t, "ChatFollow", in, root.ID, true)
	if got := must[[]string](t, "ChatFollowing", in); !slices.Contains(got, root.ID) {
		t.Fatalf("ChatFollowing = %v", got)
	}
	if got := must[[]map[string]any](t, "ListGroupMembers", g.ID); len(got) != 1 {
		t.Fatalf("members = %v", got)
	}
	if got := must[[]map[string]any](t, "GroupRoles", g.ID); len(got) == 0 {
		t.Fatal("no roles")
	}
	must[any](t, "SaveSpaceMeta", g.ID, "Другое имя", "о месте")
	var invite string
	eventually(t, "an invitation", func() bool {
		s, err := page[string](t, "GetGroupInvite", g.ID)
		invite = s
		return err == nil && s != ""
	})
	if p := must[map[string]any](t, "InspectGroupInvite", invite); p["groupId"] != g.ID {
		t.Fatalf("InspectGroupInvite = %v", p)
	}
	d, err := DescribeCall("JoinGroup", invite)
	// the digits of this space, not the prefix every space ID starts with
	short := strings.TrimPrefix(g.ID, "fog_grp2_")[:8]
	if err != nil || !strings.Contains(d, `"kind":"space"`) || !strings.Contains(d, `"node":"`+short+`"`) || strings.Contains(d, "Другое") {
		t.Fatalf("DescribeCall(JoinGroup) = %s, %v", d, err)
	}
	if _, err := DescribeCall("JoinGroup", "secretvalue"); err == nil || strings.Contains(err.Error(), "secretvalue") {
		t.Fatalf("DescribeCall of a bad invitation: %v", err)
	}
	eventually(t, "signals of the space", func() bool {
		return slices.ContainsFunc(cb.all(), func(e string) bool {
			return strings.Contains(e, `"event":"conv:change"`) && strings.Contains(e, g.ID)
		})
	})
	for _, e := range cb.all() {
		for _, text := range []string{"секрет", "Тайное", "Другое имя", "болталка"} {
			if strings.Contains(e, text) {
				t.Fatalf("an event carries a text: %s", e)
			}
		}
	}
}

// What the screens hear of a space is its kind and ID; the names, the texts and the calls stay out.
func TestAGroupEventIsASignal(t *testing.T) {
	for _, kind := range []string{"requests", "members", "added", "removed", "history", "look"} {
		j, ok := groupSignal(v2api.GroupEvent{Kind: kind, GroupID: "g1", Title: "название", From: "имя", Reason: "deleted"})
		if !ok || !strings.Contains(j, `"event":"group:event"`) || !strings.Contains(j, `"kind":"`+kind+`"`) || !strings.Contains(j, `"groupId":"g1"`) {
			t.Errorf("%s: %q %v", kind, j, ok)
		}
		if strings.Contains(j, "название") || strings.Contains(j, "имя") {
			t.Errorf("%s carries a name: %s", kind, j)
		}
		if (kind == "removed") != strings.Contains(j, "deleted") {
			t.Errorf("%s: the reason: %s", kind, j)
		}
	}
	for _, kind := range []string{"message", "call", "callend", "calldanmaku"} {
		if j, ok := groupSignal(v2api.GroupEvent{Kind: kind, GroupID: "g1"}); ok {
			t.Errorf("%s is told: %s", kind, j)
		}
	}
}

func TestTheStateSignals(t *testing.T) {
	var e struct {
		Event string         `json:"event"`
		Data  map[string]any `json:"data"`
	}
	stale := v2api.MessageStateDTO{PeerID: "p1", ID: "ev1", State: "stale", Reason: "why"}
	if err := json.Unmarshal([]byte(messageStateEvent(stale)), &e); err != nil || e.Event != "message:state" || e.Data["id"] != "ev1" ||
		e.Data["state"] != "stale" || e.Data["peer_id"] != "p1" || e.Data["reason"] != "why" {
		t.Fatalf("message:state = %+v, %v", e, err)
	}
	var seen presence
	first := seen.changes(map[string]bool{"a": true, "b": false})
	if len(first) != 1 || !strings.Contains(first[0], `"event":"peer:state"`) || !strings.Contains(first[0], `"peer_id":"a"`) || !strings.Contains(first[0], `"online":true`) {
		t.Fatalf("first look = %v", first)
	}
	if got := seen.changes(map[string]bool{"a": true, "b": false}); len(got) != 0 {
		t.Fatalf("nothing moved: %v", got)
	}
	got := seen.changes(map[string]bool{"b": true}) // a is not a contact any more
	if len(got) != 1 || !strings.Contains(got[0], `"peer_id":"b"`) {
		t.Fatalf("b came up: %v", got)
	}
	got = seen.changes(map[string]bool{"b": false})
	if len(got) != 1 || !strings.Contains(got[0], `"online":false`) {
		t.Fatalf("b went away: %v", got)
	}
}

type gatedCallbacks struct {
	fakeCallbacks
	gate    chan struct{}
	entered chan struct{} // told once, when the first event is with the app
	mu      sync.Mutex
	got     []string
}

func (g *gatedCallbacks) OnEvent(j string) {
	select {
	case g.entered <- struct{}{}:
	default:
	}
	<-g.gate
	g.mu.Lock()
	g.got = append(g.got, j)
	g.mu.Unlock()
}

// An event that falls out of the full queue is said: the window then reads again (android-client §2.4).
func TestALostEventIsSaid(t *testing.T) {
	cb := &gatedCallbacks{gate: make(chan struct{}), entered: make(chan struct{}, 1)}
	p := newPump(cb)
	defer p.close()
	// the app is stuck on a first event before the queue overflows: all that falls out is one gap, said once. A pump
	// that woke in the middle of the overflow would rightly say two.
	p.emit(event(map[string]any{"kind": "x"}))
	<-cb.entered
	for range queueSize + 20 {
		p.emit(event(map[string]any{"kind": "x"}))
	}
	close(cb.gate)
	deadline := time.Now().Add(5 * time.Second)
	for {
		cb.mu.Lock()
		n := 0
		for _, j := range cb.got {
			if strings.Contains(j, `"event":"efbridge:resync"`) {
				n++
			}
		}
		total := len(cb.got)
		cb.mu.Unlock()
		if n == 1 && total == queueSize+2 { // the first, the word of the gap and a full queue
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d resync signals in %d events", n, total)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// SPACE-WEBLINK-3b: the phone has no listener of its own, so the invitation it makes is a :3 one, and it
// has its https form on the build's join page (mobile.go gives the core the page).
func TestASpaceInvitationOfThePhoneHasItsHttpsForm(t *testing.T) {
	_, line := entryHost(t)
	cb := newAppCallbacks()
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	g := must[groupView](t, "CreateGroup", "Тайное место", "", "group")
	var inv struct {
		Link    string `json:"link"`
		WebLink string `json:"webLink"`
	}
	eventually(t, "an invitation with a link", func() bool {
		out, err := page[struct {
			Link    string `json:"link"`
			WebLink string `json:"webLink"`
		}](t, "GroupInviteCreate", g.ID, map[string]any{"hours": 1})
		inv = out
		return err == nil && out.Link != ""
	})
	data, three := strings.CutPrefix(inv.Link, "echofog-group:3:")
	if !three {
		t.Fatalf("an invitation of a phone is %.24q, want a :3 one", inv.Link)
	}
	want := "https://admiralcore.github.io/echofog/join/#group/v3_" + data
	if inv.WebLink != want {
		t.Fatalf("web link %.80q, want %.80q", inv.WebLink, want)
	}
}
