package v2api

import "github.com/echofog/echofog-core/pkg/dto"

// ---- drafts (E29-DRAFT-1b): kept on this device by the app layer, in the profile's encrypted store ------------

// ChatDraftPut keeps the draft of a field; an empty one is forgotten.
func (b *MsgBackend) ChatDraftPut(d dto.DraftDTO) error { return nil }

// ChatDrafts lists the drafts kept.
func (b *MsgBackend) ChatDrafts() ([]dto.DraftDTO, error) { return nil, nil }
