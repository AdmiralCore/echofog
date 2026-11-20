package main

import (
	"errors"
	"time"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/echofog/echofog-core/pkg/dto"
)

// red stubs (SEC-WV-1)

var errFileTicket = errors.New("this file was not chosen in this window, or the choice has expired")

const (
	fileTicketTTL   = 5 * time.Minute
	maxDroppedFiles = 20
)

type PickedFile struct {
	Token string `json:"token"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
}

type fileTickets struct {
	now func() time.Time
}

func newFileTickets() *fileTickets { return &fileTickets{now: time.Now} }

func (t *fileTickets) issue(path string) string { return path }

func (t *fileTickets) take(token string) (string, error) { return token, nil }

func (a *App) SendPickedFile(pubKey, token string) (dto.FileTransferDTO, error) {
	return dto.FileTransferDTO{}, errNodeNotStarted
}

func (a *App) SendPickedGroupFile(groupID, channel, thread, token string) (api.GroupMessageDTO, error) {
	return api.GroupMessageDTO{}, errNodeNotStarted
}

func (a *App) OfferDroppedFiles(paths []string) ([]PickedFile, error) { return nil, nil }
