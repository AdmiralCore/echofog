package v2api

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/voice"
)

type voiceMessenger struct {
	Messenger
	ogg, levels *[]byte
	reply       *string
	sendErr     error
	clip        []byte
	clipErr     error
}

func (f voiceMessenger) SendVoiceNote(_ context.Context, _ app.ChatRef, ogg, levels []byte, replyTo, thread string) (convlog.Message, error) {
	*f.ogg, *f.levels, *f.reply = ogg, levels, replyTo+"|"+thread
	return convlog.Message{ID: "m1", Mine: true}, f.sendErr
}

func (f voiceMessenger) VoiceClip(context.Context, app.ChatRef, string) ([]byte, error) {
	return f.clip, f.clipErr
}

func (f voiceMessenger) NodeOfPeer(s string) (string, bool) { return s, true }

func newVoiceMessenger() voiceMessenger {
	return voiceMessenger{ogg: new([]byte), levels: new([]byte), reply: new(string)}
}

func TestChatSendVoiceRewrapsTheRecordingAndHandsItToTheApp(t *testing.T) {
	webm, err := os.ReadFile("webmogg/testdata/tone.webm")
	if err != nil {
		t.Fatal(err)
	}
	m := newVoiceMessenger()
	b := NewMsgBackend(m)
	got, err := b.ChatSendVoice(ChatRef{Kind: "dm", ID: "x"}, VoiceRequest{Audio: base64.StdEncoding.EncodeToString(webm),
		Levels: base64.StdEncoding.EncodeToString([]byte{1, 200, 3}), ReplyTo: "r", Thread: "t"})
	if err != nil || got.ID != "m1" {
		t.Fatalf("ChatSendVoice: %+v, %v", got, err)
	}
	if _, ms, err := voice.Sanitize(*m.ogg); err != nil || ms != 2160 {
		t.Fatalf("what reached the app: %d ms, %v", ms, err)
	}
	if string(*m.levels) != "\x01\xc8\x03" || *m.reply != "r|t" {
		t.Fatalf("levels %v, reply %q", *m.levels, *m.reply)
	}
}

func TestChatSendVoiceRefusesWhatIsNotARecordingInWordsForPeople(t *testing.T) {
	m := newVoiceMessenger()
	b := NewMsgBackend(m)
	for name, audio := range map[string]string{
		"not base64": "***",
		"not webm":   base64.StdEncoding.EncodeToString([]byte("OggS")),
		"huge":       strings.Repeat("A", 8<<20),
	} {
		_, err := b.ChatSendVoice(ChatRef{Kind: "dm", ID: "x"}, VoiceRequest{Audio: audio})
		if err == nil || *m.ogg != nil || strings.Contains(err.Error(), "webm") || !strings.ContainsAny(err.Error(), "абвгдежзиклмнопрст") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestChatVoiceClipGivesTheAudioOrSaysItIsComing(t *testing.T) {
	m := newVoiceMessenger()
	m.clip = []byte("OggS-clip")
	got, err := NewMsgBackend(m).ChatVoiceClip(ChatRef{Kind: "dm", ID: "x"}, "m1")
	if err != nil || got.Fetching || got.Audio != base64.StdEncoding.EncodeToString(m.clip) {
		t.Fatalf("clip: %+v, %v", got, err)
	}
	m.clip, m.clipErr = nil, app.ErrVoiceFetching
	got, err = NewMsgBackend(m).ChatVoiceClip(ChatRef{Kind: "dm", ID: "x"}, "m1")
	if err != nil || !got.Fetching || got.Audio != "" {
		t.Fatalf("on its way: %+v, %v", got, err)
	}
	m.clipErr = app.ErrVoiceFailed
	got, err = NewMsgBackend(m).ChatVoiceClip(ChatRef{Kind: "dm", ID: "x"}, "m1")
	if err != nil || !got.Failed || got.Fetching || got.Audio != "" {
		t.Fatalf("a download that failed: %+v, %v", got, err)
	}
	m.clipErr = app.ErrVoiceGone
	if _, err = NewMsgBackend(m).ChatVoiceClip(ChatRef{Kind: "dm", ID: "x"}, "m1"); err == nil || !strings.Contains(err.Error(), "Голосового сообщения нет") {
		t.Fatalf("gone: %v", err)
	}
}
