package node

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/echofog/echofog-core/pkg/api/v2api"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// Sound reactions (MSG-SOUNDREACT-1, docs/protocol/v2/soundreact.md): the sounds of a group's reactions, for the
// screen's player and for the manager who sets them. Only the v2 messenger has a set; others answer that there is none.

// SoundDTO is one sound of a group's set; Audio is base64 of an Ogg Opus file.
type SoundDTO struct {
	Emoji string `json:"emoji"`
	Audio string `json:"audio"`
	DurMs int    `json:"durMs"`
}

// ErrNoSounds reports a build or a chat that has no sound set.
var ErrNoSounds = errors.New("sound reactions are not available here")

type soundBackend interface {
	GroupSounds(id string) ([]convlog.Sound, error)
	GroupSound(ctx context.Context, id, emoji string, audio []byte) error
}

func (n *NodeApi) soundBackend() (soundBackend, bool) {
	b, ok := n.groupDomain().(*v2api.MsgBackend)
	if !ok {
		return nil, false
	}
	sb, ok := b.App().(soundBackend)
	return sb, ok
}

// ChatSounds is the sounds of a group's reactions (none for a direct chat).
func (n *NodeApi) ChatSounds(ref ChatRef) ([]SoundDTO, error) {
	sb, ok := n.soundBackend()
	if !ok || ref.Kind != "group" {
		return []SoundDTO{}, nil
	}
	list, err := sb.GroupSounds(ref.ID)
	if err != nil {
		return nil, v2Err(err)
	}
	out := make([]SoundDTO, 0, len(list))
	for _, s := range list {
		out = append(out, SoundDTO{Emoji: s.Emoji, Audio: base64.StdEncoding.EncodeToString(s.Audio), DurMs: s.DurMs})
	}
	return out, nil
}

// ChatSoundSet sets the sound of a reaction emoji of a group; empty audio takes it away.
func (n *NodeApi) ChatSoundSet(ref ChatRef, emoji, audioBase64 string) error {
	sb, ok := n.soundBackend()
	if !ok || ref.Kind != "group" {
		return ErrNoSounds
	}
	var audio []byte
	if audioBase64 != "" {
		var err error
		if audio, err = base64.StdEncoding.DecodeString(audioBase64); err != nil {
			return &v2UserError{Msg: "Не удалось прочитать звук"}
		}
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(sb.GroupSound(ctx, ref.ID, emoji, audio))
}
