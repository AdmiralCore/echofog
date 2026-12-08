package mobile

import (
	"errors"
	"testing"
)

type qualityView struct {
	ID     string `json:"id"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	FPS    int    `json:"fps"`
}

// PHONE-VIDEO-CALL-1: a phone sends its camera in a call, nothing heavier.
func TestThePhoneOffersTwoCameraQualities(t *testing.T) {
	phoneAndComputer(t, false)
	got := must[[]qualityView](t, "GetStreamQualities")
	if len(got) != 2 || got[0].ID != "360p30" || got[1].ID != "720p30" {
		t.Fatalf("GetStreamQualities = %+v, want 360p30 and 720p30 only", got)
	}
}

func TestThePhoneStartsOnlyACameraStream(t *testing.T) {
	phoneAndComputer(t, false)
	for _, args := range [][]any{
		{"s1", "screen", "360p30"},  // no screen share from a phone
		{"s1", "camera", "2160p60"}, // no presets of a computer
		{"s1", "camera", "1080p30"},
		{"s1", "", "360p30"}, // the core would take an empty kind for a screen
		{"s1", "camera", "unknown"},
	} {
		if _, err := page[any](t, "StartStream", args...); !errors.Is(err, errCameraOnly) {
			t.Errorf("StartStream%v = %v, want the refusal %v", args, err, errCameraOnly)
		}
	}
	// a camera at an allowed quality reaches the core, which has no call to put it in
	if _, err := page[any](t, "StartStream", "s1", "camera", "360p30"); err == nil || errors.Is(err, errCameraOnly) {
		t.Errorf("StartStream camera 360p30 outside a call = %v, want the core's own refusal", err)
	}
	for _, name := range []string{"StopScreenShare", "WatchStream", "UnwatchStream"} {
		if _, err := page[any](t, name, "s1"); errors.Is(err, errCameraOnly) {
			t.Errorf("%s was refused as not a camera", name)
		}
	}
}
