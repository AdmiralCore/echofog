package app

import "errors"

// Kinds of StorageDir.
const (
	StorageHistory = "history" // the conversation log
	StorageDB      = "db"      // the node's own database
	StorageLogs    = "logs"
)

// StorageDir is a folder the Storage screen sizes.
type StorageDir struct{ Kind, Path string }

// StorageChat is what one chat takes on this device.
type StorageChat struct {
	Ref   ChatRef
	Bytes int64
	Files int
}

// StorageUsage is what the app keeps on this device.
type StorageUsage struct {
	History, Media, Voice, Logs, DB, Total int64
	MediaFiles                             int
	Chats                                  []StorageChat // the ten chats with the most media, biggest first
	DownloadDir                            string
	MediaLimit                             int64
	AutoDownloadMax                        int64
}

// CacheCleared is the result of ClearMediaCache.
type CacheCleared struct {
	Files int
	Bytes int64
}

// DefaultMediaLimit is the media cache ceiling when the user set none: 2 GiB.
const DefaultMediaLimit int64 = 2 << 30

var errStorageStub = errors.New("app: storage not built")

// (stubs: the red commit of STORE-1)

func (a *App) StorageUsage() (StorageUsage, error)    { return StorageUsage{}, errStorageStub }
func (a *App) ClearMediaCache() (CacheCleared, error) { return CacheCleared{}, errStorageStub }
func (a *App) MediaLimit() int64                      { return 0 }
func (a *App) SetMediaLimit(bytes int64) error        { return errStorageStub }
func (a *App) PinFile(id string, pin bool) error      { return errStorageStub }
func (a *App) AutoDownload() int64                    { return 0 }
func (a *App) SetAutoDownload(maxBytes int64) error   { return errStorageStub }
