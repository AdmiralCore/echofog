package app

import (
	"log/slog"
	"sync"

	"github.com/echofog/echofog-core/internal/services/filexfer"
)

const (
	// NoticeDiskLow: less than diskWarn is left on the disk.
	NoticeDiskLow NoticeKind = "disk-low"
	// NoticeDiskFull: next to nothing is left: the store takes no writes, so letters wait at the anchor.
	NoticeDiskFull NoticeKind = "disk-full"
	// NoticeDiskOK takes the two above back.
	NoticeDiskOK NoticeKind = "disk-ok"
)

const (
	diskWarn = 200 << 20
	// diskNone is where the store has stopped writing (its reserve) by the desktop's settings.
	diskNone = 48 << 20
)

type diskWatch struct {
	mu    sync.Mutex
	state NoticeKind // "" until something was said, as good as NoticeDiskOK
}

var diskTexts = map[NoticeKind]string{
	NoticeDiskLow:  "Мало места на диске. Если оно закончится, новые сообщения будут ждать на сервере.",
	NoticeDiskFull: "Мало места: новые сообщения ждут на сервере.",
	NoticeDiskOK:   "Место на диске появилось.",
}

// checkDisk tells the window, once for each change, how it is with the room on the disk.
func (a *App) checkDisk() {
	dir := a.cfg.DiskDir
	if dir == "" {
		dir = a.cfg.FileDir
	}
	if dir == "" {
		return
	}
	free := a.cfg.FileFree
	if free == nil {
		free = filexfer.FreeSpace
	}
	n, err := free(dir)
	if err != nil {
		return
	}
	next := NoticeDiskOK
	switch {
	case n < diskNone:
		next = NoticeDiskFull
	case n < diskWarn:
		next = NoticeDiskLow
	}
	a.disk.mu.Lock()
	defer a.disk.mu.Unlock() // held while telling, so that the changes arrive in order
	if next == a.disk.state || (a.disk.state == "" && next == NoticeDiskOK) {
		return
	}
	a.disk.state = next
	slog.Warn("app: disk space", "state", string(next), "free_mb", n>>20)
	a.pushNotice(Notice{Kind: next, Text: diskTexts[next]})
}
