package mobile

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/dto"
)

// An invitation is an ordinary message of a contact: what stands where the two identifiers belong may be any
// text or address. Such a message rings nothing and no part of it becomes an event of a call.
func TestAnInvitationWithoutIdentifiersDoesNotRing(t *testing.T) {
	host, cb, phone, computer := phoneAndComputer(t, true)
	device := host.calls.Self().String()
	call32, door32 := "call_"+strings.Repeat("ab", 32), "d1."+strings.Repeat("cd", 32)
	bad := []string{
		"fogcall://СЕКРЕТНЫЙ ТЕКСТ 203.0.113.9/ещё текст http:198.51.100.7",
		"fogcall://" + call32 + "/ещё текст 203.0.113.9",
		"fogcall://СЕКРЕТНЫЙ ТЕКСТ/" + device,
		"fogcall://" + call32 + "x/" + device,
		"fogcall://" + strings.ToUpper(call32) + "/" + device,
		"fogcall://" + call32 + "/" + device + "/203.0.113.9",
		"fogcall://" + call32 + "/" + device[:62],
		"fogcall://call_" + strings.Repeat("zz", 32) + "/" + device,
	}
	ref := app.ChatRef{Kind: app.KindDM, ID: phone}
	say := func(text string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := host.app.ChatSend(ctx, ref, app.SendReq{Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	for _, text := range bad {
		say(text)
	}
	mine := map[string]string{"kind": "dm", "id": computer}
	eventually(t, "the messages arrive", func() bool {
		n := 0
		for _, m := range must[pageView](t, "ChatHistory", mine, "", 50).Messages {
			if !m.Mine && strings.HasPrefix(m.Text, "fogcall://") {
				n++
			}
		}
		return n == len(bad)
	})
	// the two forms of a real invitation still ring, and only they
	say("fogcall://" + door32 + "/" + device)
	say("fogcall://" + call32 + "/" + device)
	rung := func() []string {
		var out []string
		for _, name := range []string{"call:incoming", "call:missed"} {
			for _, r := range callEvents(cb, name) {
				id, _ := r["callId"].(string)
				coord, _ := r["coordinator"].(string)
				out = append(out, id+" "+coord)
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	eventually(t, "the real invitations ring", func() bool {
		got := rung()
		return slices.Contains(got, call32+" "+device) && slices.Contains(got, door32+" "+device)
	})
	if got := rung(); len(got) != 2 {
		t.Errorf("rang = %q, want only the two real invitations", got)
	}
	checkCallEvents(t, cb, "СЕКРЕТНЫЙ", "203.0.113.9", "198.51.100.7", "ещё текст")
}

// The streams of a call are named by whoever coordinates it or sends them. Only a name of the form a window
// gives a stream reaches the page, in the events and in the answers.
func TestOnlyStreamIdentifiersReachThePage(t *testing.T) {
	good := []string{"screen_1764844800000", "camera_1764844800001", strings.Repeat("a", 64)}
	bad := []string{"СЕКРЕТ", "a b", "http://203.0.113.9/x", "203.0.113.9", strings.Repeat("a", 65), "", "x\"y"}
	r := shownRoster(dto.CallRosterDTO{CallID: "room_1", Streams: append(slices.Clone(bad), good...)})
	if !slices.Equal(r.Streams, good) {
		t.Errorf("the streams of a roster = %q", r.Streams)
	}
	if got := rosterEvent(dto.CallRosterDTO{Streams: bad}); strings.Contains(got, "203.0.113.9") || strings.Contains(got, "СЕКРЕТ") {
		t.Errorf("the event of a roster: %s", got)
	}
	for _, id := range bad {
		s := shownSlot(dto.CallMediaSlotDTO{Slot: "v0", Kind: "video", StreamID: id, Active: true})
		if s.StreamID != "" || s.Slot != "v0" || !s.Active {
			t.Errorf("a slot of the stream %q = %+v", id, s)
		}
		if got := slotEvent(dto.CallMediaSlotDTO{StreamID: id}); id != "" && strings.Contains(got, id) {
			t.Errorf("the event of a slot carries %q", id)
		}
	}
	for _, id := range good {
		if s := shownSlot(dto.CallMediaSlotDTO{StreamID: id}); s.StreamID != id {
			t.Errorf("the stream %q is lost", id)
		}
	}
}
