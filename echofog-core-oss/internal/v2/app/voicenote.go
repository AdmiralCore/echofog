package app

import (
	"context"
	"errors"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// A voice note (E29-VOICE-1) is an ordinary chat message with a clip as a file.
var (
	ErrVoiceFetching = errors.New("the voice message is still being downloaded")
	ErrVoiceGone     = errors.New("the voice message is not on this device")
)

// SendVoiceNote sends the Ogg Opus clip as a voice message of the chat.
func (a *App) SendVoiceNote(ctx context.Context, ref ChatRef, ogg, levels []byte, replyTo, thread string) (convlog.Message, error) {
	return convlog.Message{}, ErrFilesOff
}

// VoiceClip is the clean clip of a voice message of the chat.
func (a *App) VoiceClip(ctx context.Context, ref ChatRef, msgID string) ([]byte, error) {
	return nil, ErrVoiceGone
}
