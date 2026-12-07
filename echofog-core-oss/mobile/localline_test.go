package mobile

import (
	"encoding/json"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// 1087: the phone's window hears of a new local line too: the bridge passes on only an event with the desktop's
// name, so without it the open chat would not read its lines again.
func TestALocalLineReachesThePhonesWindow(t *testing.T) {
	var ev struct {
		Event string
		Data  struct{ Kind string }
	}
	if err := json.Unmarshal([]byte(noticeEvent(app.Notice{Kind: app.NoticeLocalLine})), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Event != "app:notice" || ev.Data.Kind != string(app.NoticeLocalLine) {
		t.Fatalf("%+v", ev)
	}
}
