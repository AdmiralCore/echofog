package v2api

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/voice"
	"github.com/echofog/echofog-core/pkg/api/v2api/webmogg"
)

// maxLevels bounds the loudness of a recording as it comes from the window: one level per 20 ms of five minutes.
const maxLevels = voice.MaxDurationMS / 20

// recording turns what the window recorded into the Ogg clip of a voice message and its length.
func recording(req VoiceRequest) (ogg, levels []byte, ms uint32, err error) {
	if len(req.Audio) > base64.StdEncoding.EncodedLen(webmogg.MaxInput) {
		return nil, nil, 0, voice.ErrTooLarge
	}
	webm, err := base64.StdEncoding.DecodeString(req.Audio)
	if err != nil {
		return nil, nil, 0, voice.ErrOgg
	}
	ogg, err = webmogg.Remux(webm)
	switch {
	case errors.Is(err, webmogg.ErrTooLarge):
		return nil, nil, 0, voice.ErrTooLarge
	case err != nil:
		return nil, nil, 0, fmt.Errorf("%w: %v", voice.ErrOgg, err)
	}
	if _, ms, err = voice.Sanitize(ogg); err != nil {
		return nil, nil, 0, err
	}
	// the loudness is only a picture: without it the waveform is flat
	if len(req.Levels) <= base64.StdEncoding.EncodedLen(maxLevels) {
		levels, _ = base64.StdEncoding.DecodeString(req.Levels)
	}
	return ogg, levels, ms, nil
}

// ChatSendVoice sends a recording as a voice message of the chat. Only its length and size are logged.
func (b *MsgBackend) ChatSendVoice(ref ChatRef, req VoiceRequest) (ChatMessage, error) {
	ogg, levels, ms, err := recording(req)
	if err != nil {
		slog.Warn("voice message refused", "base64_bytes", len(req.Audio), "err", err)
		return ChatMessage{}, Err(err)
	}
	ctx, cancel := Ctx()
	defer cancel()
	m, err := b.app.SendVoiceNote(ctx, AppRef(ref), ogg, levels, req.ReplyTo, req.Thread)
	if err != nil {
		// as with ChatSend: a message that is written comes back with the error, the window does not record it again
		if m.ID != "" {
			return b.names().msg(m), Err(err)
		}
		return ChatMessage{}, Err(err)
	}
	slog.Info("voice message sent", "duration_ms", ms, "bytes", len(ogg))
	return b.names().msg(m), nil
}

// ChatVoiceClip is the audio of a voice message; a clip that is still on its way, or whose download failed, says so.
func (b *MsgBackend) ChatVoiceClip(ref ChatRef, id string) (VoiceClipDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	clip, err := b.app.VoiceClip(ctx, AppRef(ref), id)
	switch {
	case errors.Is(err, app.ErrVoiceFetching):
		return VoiceClipDTO{Fetching: true}, nil
	case errors.Is(err, app.ErrVoiceFailed):
		return VoiceClipDTO{Failed: true}, nil
	case err != nil:
		return VoiceClipDTO{}, Err(err)
	}
	return VoiceClipDTO{Audio: base64.StdEncoding.EncodeToString(clip)}, nil
}
