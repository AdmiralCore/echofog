package main

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/echofog/echofog-core/pkg/logging"
)

// The Storage screen (STORE-1): what the app keeps on this computer and the limits of the media cache.

// logsSize adds up the folder of the log file.
func logsSize() int64 {
	dir := filepath.Dir(logging.DefaultFilePath())
	if dir == "" || dir == "." {
		return 0
	}
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil && info.Mode().IsRegular() {
			n += info.Size()
		}
		return nil
	})
	return n
}

// GetStorageUsage is what the app keeps on this computer, in bytes: history, media, voice messages, logs, the
// database, the ten chats with the most media, the download folder and the cache settings.
func (a *App) GetStorageUsage() (dto.StorageUsageDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return dto.StorageUsageDTO{}, errors.New("node not started")
	}
	u, err := nodeAPI.StorageUsage()
	if err != nil {
		return u, err
	}
	u.Logs = logsSize()
	u.Total += u.Logs
	return u, nil
}

// ClearMediaCache removes the received files that are not pinned; the history and the unaccepted files stay.
func (a *App) ClearMediaCache() (dto.CacheClearedDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return dto.CacheClearedDTO{}, errors.New("node not started")
	}
	return nodeAPI.ClearMediaCache()
}

// SetMediaLimit sets the ceiling of the media cache, in bytes.
func (a *App) SetMediaLimit(bytes int64) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errors.New("node not started")
	}
	return nodeAPI.SetMediaLimit(bytes)
}

// SetAutoDownload sets the size, in bytes, up to which a picture or a video from a contact is fetched without asking;
// zero turns it off.
func (a *App) SetAutoDownload(maxBytes int64) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errors.New("node not started")
	}
	return nodeAPI.SetAutoDownload(maxBytes)
}

// SetVoiceAutoDownload turns the automatic download of voice messages on or off.
func (a *App) SetVoiceAutoDownload(on bool) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errors.New("node not started")
	}
	return nodeAPI.SetVoiceAutoDownload(on)
}

// PinFile keeps a received file out of the clean-up of the media cache, or lets it go.
func (a *App) PinFile(id string, pin bool) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errors.New("node not started")
	}
	return nodeAPI.PinFile(id, pin)
}
