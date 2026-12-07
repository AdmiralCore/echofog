package app

import (
	"log/slog"
	"sync"
	"time"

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
	// diskRepeat: a warning that still holds is said again, for a window that was not there to hear it (on a phone
	// the window comes and goes while the core runs).
	diskRepeat = time.Minute
)

type diskWatch struct {
	mu    sync.Mutex
	state NoticeKind // "" until something was said, as good as NoticeDiskOK
	told  time.Time  // when it was last said
}

var diskTexts = map[NoticeKind]string{
	NoticeDiskLow:  "Мало места на диске. Если оно закончится, новые сообщения будут ждать на сервере.",
	NoticeDiskFull: "Мало места: новые сообщения ждут на сервере.",
	NoticeDiskOK:   "Место на диске появилось.",
}

// checkDisk tells the window, on each change and again every diskRepeat while room is short, how it is with the room on the disk.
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
	switch {
	case next != a.disk.state && !(a.disk.state == "" && next == NoticeDiskOK):
		a.disk.state = next
		slog.Warn("app: disk space", "state", string(next), "free_mb", n>>20) // the log gets each change once
	case next == NoticeDiskOK || time.Since(a.disk.told) < diskRepeat:
		return
	}
	a.disk.told = time.Now()
	a.pushNotice(Notice{Kind: next, Text: diskTexts[next]})
}
