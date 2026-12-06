package v2api

import (
	"github.com/echofog/echofog-core/pkg/dto"
)

// PendingChat answers ErrNotBuilt for the chat domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type PendingChat struct{}

func (PendingChat) Achievements(bool) (AchievementsDTO, error) {
	return AchievementsDTO{}, ErrNotBuilt
}

func (PendingChat) ChatAttachments(ref ChatRef) (ChatAttachments, error) {
	return ChatAttachments{}, ErrNotBuilt
}

func (PendingChat) ChatDelete(ref ChatRef, id string) error {
	return ErrNotBuilt
}

func (PendingChat) ChatEdit(ref ChatRef, id, text string) error {
	return ErrNotBuilt
}

func (PendingChat) ChatHistory(ref ChatRef, cursor string, limit int) (ChatPage, error) {
	return ChatPage{}, ErrNotBuilt
}

func (PendingChat) ChatForward(src ChatRef, msgID string, dst ChatRef) (ChatMessage, error) {
	return ChatMessage{}, ErrNotBuilt
}

func (PendingChat) ChatMarkRead(ref ChatRef, id string) error {
	return ErrNotBuilt
}

func (PendingChat) ChatMessage(ref ChatRef, id string) (ChatMessage, error) {
	return ChatMessage{}, ErrNotBuilt
}

func (PendingChat) ChatPin(ref ChatRef, id string, on bool) error {
	return ErrNotBuilt
}

func (PendingChat) ChatPollSend(ref ChatRef, req PollRequest) (ChatMessage, error) {
	return ChatMessage{}, ErrNotBuilt
}

func (PendingChat) ChatPollVote(ref ChatRef, id string, choices []int) error {
	return ErrNotBuilt
}

func (PendingChat) ChatPollClose(ref ChatRef, id string) error {
	return ErrNotBuilt
}

func (PendingChat) ChatPins(ref ChatRef) ([]ChatMessage, error) {
	return nil, ErrNotBuilt
}

func (PendingChat) ChatSearch(ref ChatRef, query, cursor string, limit int) (ChatSearchPage, error) {
	return ChatSearchPage{}, ErrNotBuilt
}

func (PendingChat) ChatReact(ref ChatRef, id, emoji string, on bool) error {
	return ErrNotBuilt
}

func (PendingChat) ChatRows() ([]ConversationDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingChat) ChatSend(ref ChatRef, req SendRequest) (ChatMessage, error) {
	return ChatMessage{}, ErrNotBuilt
}

func (PendingChat) ChatSendVoice(ref ChatRef, req VoiceRequest) (ChatMessage, error) {
	return ChatMessage{}, ErrNotBuilt
}

func (PendingChat) ChatVoiceClip(ref ChatRef, id string) (VoiceClipDTO, error) {
	return VoiceClipDTO{}, ErrNotBuilt
}

func (PendingChat) ChatThread(ref ChatRef, root, cursor string, limit int) (ChatPage, error) {
	return ChatPage{}, ErrNotBuilt
}

func (PendingChat) Conversations() ([]ConversationDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingChat) GetMessages(contactID string, limit int, beforeTimestamp uint64) ([]dto.MessageDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingChat) ListSavedMessages() ([]dto.SavedMessageDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingChat) MessageHandler() <-chan *dto.MessageDTO {
	return ClosedChannel[*dto.MessageDTO]()
}

func (PendingChat) OnMessageState(cb func(MessageStateDTO)) {
}

func (PendingChat) ResetEncryptionSession(peerID string) error {
	return ErrNotBuilt
}

func (PendingChat) SaveMessage(m dto.SavedMessageDTO) (dto.SavedMessageDTO, error) {
	return dto.SavedMessageDTO{}, ErrNotBuilt
}

func (PendingChat) SendMessage(pubKeyHex string, text string) error {
	return ErrNotBuilt
}

func (PendingChat) SubscribeConversations(cb func(ConvChange)) {
}

func (PendingChat) UnsaveMessage(id string) error {
	return ErrNotBuilt
}
