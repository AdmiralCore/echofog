package v2api

import (
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/dto"
)

// ---- drafts (E29-DRAFT-1b): kept on this device by the app layer, in the profile's encrypted store ------------

// ChatDraftPut keeps the draft of a field; an empty one is forgotten.
func (b *MsgBackend) ChatDraftPut(d dto.DraftDTO) error {
	return Err(b.app.DraftPut(app.Draft{Key: d.Key, Text: d.Text, ReplyID: d.ReplyID, ReplySender: d.ReplySender, ReplyMine: d.ReplyMine}))
}

// ChatDrafts lists the drafts kept.
func (b *MsgBackend) ChatDrafts() ([]dto.DraftDTO, error) {
	list, err := b.app.Drafts()
	if err != nil {
		return nil, Err(err)
	}
	out := make([]dto.DraftDTO, 0, len(list))
	for _, d := range list {
		out = append(out, dto.DraftDTO{Key: d.Key, Text: d.Text, ReplyID: d.ReplyID, ReplySender: d.ReplySender, ReplyMine: d.ReplyMine})
	}
	return out, nil
}
