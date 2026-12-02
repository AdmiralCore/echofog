package v2api

import (
	"github.com/echofog/echofog-core/pkg/dto"
)

// v2PendingChat answers ErrV2NotBuilt for the chat domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type v2PendingChat struct{}

func (v2PendingChat) Achievements(bool) (AchievementsDTO, error) {
	return AchievementsDTO{}, ErrV2NotBuilt
}

func (v2PendingChat) ChatAttachments(ref ChatRef) (ChatAttachments, error) {
	return ChatAttachments{}, ErrV2NotBuilt
}

func (v2PendingChat) ChatDelete(ref ChatRef, id string) error {
	return ErrV2NotBuilt
}

func (v2PendingChat) ChatEdit(ref ChatRef, id, text string) error {
	return ErrV2NotBuilt
}

func (v2PendingChat) ChatHistory(ref ChatRef, cursor string, limit int) (ChatPage, error) {
	return ChatPage{}, ErrV2NotBuilt
}

func (v2PendingChat) ChatMarkRead(ref ChatRef, id string) error {
	return ErrV2NotBuilt
}

func (v2PendingChat) ChatMessage(ref ChatRef, id string) (ChatMessage, error) {
	return ChatMessage{}, ErrV2NotBuilt
}

func (v2PendingChat) ChatPin(ref ChatRef, id string, on bool) error {
	return ErrV2NotBuilt
}

func (v2PendingChat) ChatPins(ref ChatRef) ([]ChatMessage, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingChat) ChatReact(ref ChatRef, id, emoji string, on bool) error {
	return ErrV2NotBuilt
}

func (v2PendingChat) ChatRows() ([]ConversationDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingChat) ChatSend(ref ChatRef, req SendRequest) (ChatMessage, error) {
	return ChatMessage{}, ErrV2NotBuilt
}

func (v2PendingChat) ChatThread(ref ChatRef, root, cursor string, limit int) (ChatPage, error) {
	return ChatPage{}, ErrV2NotBuilt
}

func (v2PendingChat) Conversations() ([]ConversationDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingChat) GetMessages(contactID string, limit int, beforeTimestamp uint64) ([]dto.MessageDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingChat) ListSavedMessages() ([]dto.SavedMessageDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingChat) MessageHandler() <-chan *dto.MessageDTO {
	return closedChannel[*dto.MessageDTO]()
}

func (v2PendingChat) OnMessageState(cb func(MessageStateDTO)) {
}

func (v2PendingChat) ResetEncryptionSession(peerID string) error {
	return ErrV2NotBuilt
}

func (v2PendingChat) SaveMessage(m dto.SavedMessageDTO) (dto.SavedMessageDTO, error) {
	return dto.SavedMessageDTO{}, ErrV2NotBuilt
}

func (v2PendingChat) SendMessage(pubKeyHex string, text string) error {
	return ErrV2NotBuilt
}

func (v2PendingChat) SubscribeConversations(cb func(ConvChange)) {
}

func (v2PendingChat) UnsaveMessage(id string) error {
	return ErrV2NotBuilt
}
