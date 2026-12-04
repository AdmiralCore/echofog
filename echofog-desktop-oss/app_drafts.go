package main

import (
	"errors"

	"github.com/echofog/echofog-core/pkg/dto"
)

// ChatDraftPut keeps what is written in a field and not sent, in the profile's encrypted store.
func (a *App) ChatDraftPut(d dto.DraftDTO) error {
	n := a.getAPI()
	if n == nil {
		return errors.New("node not started")
	}
	return n.ChatDraftPut(d)
}

// ChatDrafts lists the drafts kept.
func (a *App) ChatDrafts() ([]dto.DraftDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errors.New("node not started")
	}
	return n.ChatDrafts()
}
