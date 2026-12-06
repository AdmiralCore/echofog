package v2api

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A call answered on another device of the account reaches the screen, so that it stops ringing (MULTIDEVICE-3-SYNC).
func TestAnsweredElsewhereReachesTheScreen(t *testing.T) {
	var got []IncomingCall
	r := &ringer{cb: func(c IncomingCall) { got = append(got, c) }}
	r.call(app.CallEvent{CallID: "call_1", State: app.CallElsewhere, At: time.Now()})
	r.call(app.CallEvent{CallID: "call_2", State: app.CallAccepted, At: time.Now()})
	if len(got) != 1 || got[0].CallID != "call_1" || !got[0].Elsewhere || got[0].Missed {
		t.Fatalf("the screen got %+v", got)
	}
}
