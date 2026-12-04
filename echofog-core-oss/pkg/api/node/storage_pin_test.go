package node

import (
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// pinFileApp answers the storage calls the way the app does when a file is in the wrong state.
type pinFileApp struct{ *fakeMsg }

func (pinFileApp) StorageUsage() (app.StorageUsage, error)    { return app.StorageUsage{}, nil }
func (pinFileApp) ClearMediaCache() (app.CacheCleared, error) { return app.CacheCleared{}, nil }
func (pinFileApp) SetMediaLimit(int64) error                  { return nil }
func (pinFileApp) SetAutoDownload(int64) error                { return nil }
func (pinFileApp) PinFile(string, bool) error                 { return app.ErrBadState }
func (pinFileApp) SetVoiceAutoDownload(bool) error            { return nil }

type voiceSettingApp struct {
	pinFileApp
	set *[]bool
}

func (a voiceSettingApp) SetVoiceAutoDownload(on bool) error { *a.set = append(*a.set, on); return nil }

func TestTheVoiceDownloadSettingReachesTheAppAndTheScreen(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	var set []bool
	api.AttachV2Messenger(voiceSettingApp{pinFileApp{&fakeMsg{}}, &set})
	if err := api.SetVoiceAutoDownload(false); err != nil || len(set) != 1 || set[0] {
		t.Fatalf("set: %v %v", set, err)
	}
	if !storageUsageDTO(app.StorageUsage{VoiceAutoDownload: true}).VoiceAutoDownload {
		t.Fatal("the screen is not told the setting")
	}
}

// The window gets the readable sentence for the reason, not the app's English error text.
func TestPinFileHandsTheWindowAReadableText(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2Messenger(pinFileApp{&fakeMsg{}})
	err := api.PinFile("x", true)
	if err == nil {
		t.Fatal("a file in the wrong state was pinned")
	}
	if err.Error() == app.ErrBadState.Error() || strings.Contains(err.Error(), "state") {
		t.Fatalf("the window gets the raw English text: %q", err.Error())
	}
	if want := app.UserMessage(app.ErrBadState); err.Error() != want {
		t.Fatalf("the window gets %q, want %q", err.Error(), want)
	}
}
