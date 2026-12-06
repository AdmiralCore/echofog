package mobile

import (
	"testing"
)

type groupCallView struct {
	CallID      string `json:"callId"`
	Coordinator string `json:"coordinator"`
	Room        string `json:"room"`
}

// PHONE-GROUP-CALL-1: the calls of a group and of its voice rooms answer on the phone through the desktop's names.
func TestTheCallsOfAGroupAndOfItsRooms(t *testing.T) {
	_, line := entryHost(t)
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	g := must[groupView](t, "CreateGroup", "Звонилка", "", "group")
	if got := must[*groupCallView](t, "ActiveGroupCall", g.ID); got != nil {
		t.Fatalf("a call before any: %+v", got)
	}
	c := must[groupCallView](t, "StartGroupCall", g.ID)
	if c.CallID == "" || c.Room != "" {
		t.Fatalf("StartGroupCall = %+v", c)
	}
	if a := must[*groupCallView](t, "ActiveGroupCall", g.ID); a == nil || a.CallID != c.CallID {
		t.Fatalf("ActiveGroupCall = %+v, want %s", a, c.CallID)
	}
	must[any](t, "KeepGroupCallAlive", g.ID, c.CallID, c.Coordinator)
	must[any](t, "EndGroupCall", g.ID, c.CallID)
	if a := must[*groupCallView](t, "ActiveGroupCall", g.ID); a != nil {
		t.Fatalf("a call after its end: %+v", a)
	}
	// a voice room
	ref := map[string]string{"kind": "group", "id": g.ID}
	room := must[channelView](t, "ChatChannelSave", ref, map[string]any{"name": "голосовая", "voice": true})
	r := must[groupCallView](t, "StartRoomCall", g.ID, room.ID)
	if r.CallID == "" || r.Room != room.ID {
		t.Fatalf("StartRoomCall = %+v", r)
	}
	must[any](t, "KeepRoomCallAlive", g.ID, room.ID, r.CallID, r.Coordinator)
	must[[]map[string]any](t, "ChatVoiceRoster", ref, room.ID)
	must[any](t, "LeaveRoomCall", g.ID, room.ID, r.CallID)
	must[any](t, "EndRoomCall", g.ID, room.ID, r.CallID)
	// what is not a group is refused in words, not with the core's text
	if _, err := page[groupCallView](t, "StartGroupCall", "fog_grp2_nothing"); err == nil {
		t.Fatal("a call of a group that is not there")
	}
}
