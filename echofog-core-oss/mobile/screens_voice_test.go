package mobile

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type clipView struct {
	Audio    string `json:"audio"`
	Fetching bool   `json:"fetching"`
	Failed   bool   `json:"failed"`
}

// A voice message recorded by the phone's page goes through the desktop's names, and the computer plays it.
func TestAVoiceMessageOfThePhoneIsHeardOnTheComputer(t *testing.T) {
	host, line := entryHost(t)
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	self := call(t, "self", "{}")["node"].(string)
	var own string
	eventually(t, "the phone has a contact link", func() bool {
		st := must[map[string]any](t, "GetAccessStatus")
		own, _ = st["link"].(string)
		return strings.HasPrefix(own, "echofog://")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	theirs, err := host.app.ContactLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hostNode := host.account.NodeID()
	hostHex := hex.EncodeToString(hostNode[:])
	must[contactView](t, "AddContactByKey", theirs.URL, "Хозяин")
	if _, err := host.app.AddByLink(ctx, own); err != nil {
		t.Fatal(err)
	}
	webm, err := os.ReadFile(filepath.Join("..", "pkg", "api", "v2api", "webmogg", "testdata", "tone.webm"))
	if err != nil {
		t.Fatal(err)
	}
	ref := map[string]string{"kind": "dm", "id": hostHex}
	req := map[string]any{"audio": base64.StdEncoding.EncodeToString(webm), "levels": base64.StdEncoding.EncodeToString([]byte{10, 40, 90})}
	sent := must[msgView](t, "ChatSendVoice", ref, req)
	if sent.ID == "" || !sent.Mine {
		t.Fatalf("the phone's own voice message: %+v", sent)
	}
	theirRef := map[string]string{"kind": "dm", "id": self}
	var got msgView
	eventually(t, "the voice message arrives on the computer", func() bool {
		p := hostCall[pageView](t, host, "ChatHistory", theirRef, "", 20)
		for _, m := range p.Messages {
			if !m.Mine {
				got = m
				return true
			}
		}
		return false
	})
	eventually(t, "the computer has the clip to play", func() bool {
		c := hostCall[clipView](t, host, "ChatVoiceClip", theirRef, got.ID)
		return c.Audio != ""
	})
	// the answer of the computer: a clip comes the other way too, and the phone can play it
	hostWebm := req
	back := hostCall[msgView](t, host, "ChatSendVoice", theirRef, hostWebm)
	var heard string
	eventually(t, "the phone has the computer's clip", func() bool {
		p := must[pageView](t, "ChatHistory", ref, "", 20)
		for _, m := range p.Messages {
			if !m.Mine && m.ID != "" {
				heard = m.ID
				return true
			}
		}
		return false
	})
	_ = back
	eventually(t, "the phone plays it", func() bool {
		return must[clipView](t, "ChatVoiceClip", ref, heard).Audio != ""
	})
	must[any](t, "SetVoiceAutoDownload", false)
	must[any](t, "SetVoiceAutoDownload", true)
}
