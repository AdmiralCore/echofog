package v2api

// ChatSendVoice sends a recording as a voice message of the chat.
func (b *MsgBackend) ChatSendVoice(ref ChatRef, req VoiceRequest) (ChatMessage, error) {
	return ChatMessage{}, ErrNotBuilt
}

// ChatVoiceClip is the audio of a voice message.
func (b *MsgBackend) ChatVoiceClip(ref ChatRef, id string) (VoiceClipDTO, error) {
	return VoiceClipDTO{}, ErrNotBuilt
}
