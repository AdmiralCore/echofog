package node

import (
	"errors"
	"github.com/echofog/echofog-core/pkg/api/v2api"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/dto"
)

// The Storage screen (STORE-1): sizes, the media cache and its limit. Only the protocol 2 app layer keeps them.

// ErrNoStorage is returned when the app layer that keeps the storage is not there yet (or this is protocol 1).
var ErrNoStorage = errors.New("storage is not available")

type storageApp interface {
	StorageUsage() (app.StorageUsage, error)
	ClearMediaCache() (app.CacheCleared, error)
	SetMediaLimit(bytes int64) error
	SetAutoDownload(maxBytes int64) error
	SetVoiceAutoDownload(on bool) error
	PinFile(id string, pin bool) error
}

func (n *NodeApi) storageApp() (storageApp, error) {
	if b, ok := n.backends.file.(*v2api.MsgBackend); ok && b != nil {
		if s, ok := b.App().(storageApp); ok {
			return s, nil
		}
	}
	return nil, ErrNoStorage
}

func chatIDOf(r app.ChatRef) string {
	if r.Kind == app.KindGroup {
		return "g:" + r.ID
	}
	return "d:" + r.ID
}

func storageUsageDTO(u app.StorageUsage) dto.StorageUsageDTO {
	out := dto.StorageUsageDTO{History: u.History, Media: u.Media, Voice: u.Voice, Logs: u.Logs, DB: u.DB, Total: u.Total,
		MediaFiles: u.MediaFiles, Chats: make([]dto.StorageChatDTO, 0, len(u.Chats)), DownloadDir: u.DownloadDir,
		MediaLimit: u.MediaLimit, AutoDownloadMax: u.AutoDownloadMax, VoiceAutoDownload: u.VoiceAutoDownload}
	for _, c := range u.Chats {
		out.Chats = append(out.Chats, dto.StorageChatDTO{ChatID: chatIDOf(c.Ref), Bytes: c.Bytes, Files: c.Files})
	}
	return out
}

// StorageUsage is what the app keeps on this computer.
func (n *NodeApi) StorageUsage() (dto.StorageUsageDTO, error) {
	s, err := n.storageApp()
	if err != nil {
		return dto.StorageUsageDTO{}, err
	}
	u, err := s.StorageUsage()
	if err != nil {
		return dto.StorageUsageDTO{}, err
	}
	return storageUsageDTO(u), nil
}

// ClearMediaCache removes the received files that are not pinned; the history and the unaccepted offers stay.
func (n *NodeApi) ClearMediaCache() (dto.CacheClearedDTO, error) {
	s, err := n.storageApp()
	if err != nil {
		return dto.CacheClearedDTO{}, err
	}
	c, err := s.ClearMediaCache()
	return dto.CacheClearedDTO{Files: c.Files, Bytes: c.Bytes}, err
}

// SetMediaLimit sets the ceiling of the media cache in bytes.
func (n *NodeApi) SetMediaLimit(bytes int64) error {
	s, err := n.storageApp()
	if err != nil {
		return err
	}
	return s.SetMediaLimit(bytes)
}

// SetAutoDownload sets the size up to which a picture or a video from a contact is fetched without asking (0: never).
func (n *NodeApi) SetAutoDownload(maxBytes int64) error {
	s, err := n.storageApp()
	if err != nil {
		return err
	}
	return s.SetAutoDownload(maxBytes)
}

// SetVoiceAutoDownload turns the automatic download of voice messages on or off.
func (n *NodeApi) SetVoiceAutoDownload(on bool) error {
	s, err := n.storageApp()
	if err != nil {
		return err
	}
	return s.SetVoiceAutoDownload(on)
}

// PinFile keeps a received file out of the media cache clean-up (or lets it go).
func (n *NodeApi) PinFile(id string, pin bool) error {
	s, err := n.storageApp()
	if err != nil {
		return err
	}
	return v2Err(s.PinFile(id, pin))
}
