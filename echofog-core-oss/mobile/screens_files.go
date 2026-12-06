package mobile

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/echofog/echofog-core/pkg/filerisk"
)

// Files on the phone (E19-PHONE-FILES-1a). The page lists, takes, declines and cancels transfers and is told
// which one changed. It never names a file and is never told where one is: choosing, opening and saving are the
// host's.

const (
	// groupOfferTTL is how long a file posted in a space is served from this device, and its copy kept
	groupOfferTTL = 14 * 24 * time.Hour
	// outboxGrace spares a copy no transfer knows of yet: the host may still be writing it
	outboxGrace = time.Hour
	// the outbox is looked through after an offer ends, and by itself this often (first soon after the start)
	outboxFirst = time.Minute
	outboxEvery = time.Hour
	// fileNewsGap is the least time between two signals of a transfer that only moved on
	fileNewsGap = 500 * time.Millisecond
)

// fileMethods are the names of the page that answer about file transfers.
func (i *instance) fileMethods() map[string]any {
	return map[string]any{
		"AccountCopyOpen":      i.accountCopyOpen,
		"AccountInvites":       i.msgs.AccountInvites,
		"AccountInvitesRevoke": i.msgs.AccountInvitesRevoke,
		"AcceptFile": func(id string) (dto.FileTransferDTO, error) {
			t, err := i.msgs.AcceptFile(id)
			return phoneTransfer(t), err
		},
		"DeclineFile": func(id string) error { return i.msgs.DeclineFile(id) },
		"CancelFile":  func(id string) error { return i.msgs.CancelFile(id) },
		"ListFileTransfers": func(peer string) ([]dto.FileTransferDTO, error) {
			list, err := i.msgs.ListFileTransfers(peer)
			for n := range list {
				list[n] = phoneTransfer(list[n])
			}
			return list, err
		},
		"IsRiskyFile": filerisk.IsRisky,
		// saved messages (PHONE-SAVED-ALBUM-1): a copy of the text, kept in the account; saving one as a file is
		// the host's (SaveTextFile)
		"ListSavedMessages": func() ([]dto.SavedMessageDTO, error) { return i.msgs.ListSavedMessages() },
		"SaveMessage":       func(m dto.SavedMessageDTO) (dto.SavedMessageDTO, error) { return i.msgs.SaveMessage(m) },
		"UnsaveMessage":     func(id string) error { return i.msgs.UnsaveMessage(id) },
	}
}

// phoneTransfer is a transfer as the page may see it: no path, also not one inside the text of a failure.
func phoneTransfer(t dto.FileTransferDTO) dto.FileTransferDTO {
	t.Path = ""
	if strings.ContainsAny(t.Error, `/\`) {
		const full = "no space left on device"
		if strings.Contains(t.Error, full) {
			t.Error = full
		} else {
			t.Error = "failed"
		}
	}
	return t
}

// fileEvent is the signal of a changed transfer: its ID, and the window reads the rest by Call.
func fileEvent(id string) string {
	return event(map[string]any{"source": "chat", "kind": "file.changed", "event": "file:transfer",
		"data": map[string]any{"id": id}})
}

// fileNews says which changes are worth a signal: the core tells of every chunk, and the queue of events is short.
type fileNews struct {
	mu   sync.Mutex
	told map[string]toldFile
}

type toldFile struct {
	what string
	at   time.Time
}

func (n *fileNews) worth(t app.Transfer, now time.Time) bool {
	what := fmt.Sprint(t.State, t.Stalled, t.Error, t.Delivered, t.Cleared, t.Pinned)
	n.mu.Lock()
	defer n.mu.Unlock()
	if last, ok := n.told[t.ID]; ok && last.what == what && now.Sub(last.at) < fileNewsGap {
		return false
	}
	if n.told == nil {
		n.told = map[string]toldFile{}
	}
	n.told[t.ID] = toldFile{what, now}
	return true
}

// watchFiles tells the window of changed transfers and keeps the outbox to the copies that are needed. The
// returned function ends both.
func (i *instance) watchFiles(a *app.App) func() {
	news := &fileNews{}
	kick, stop, done := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
	unsubscribe := a.OnFileTransfer(func(t app.Transfer) {
		if news.worth(t, time.Now()) {
			i.ev.emit(fileEvent(t.ID))
		}
		ended := t.State == app.FileDone || t.State == app.FileDeclined || t.State == app.FileCancelled || t.State == app.FileFailed
		if t.Dir == app.DirOut && ended && !t.Cleared {
			select {
			case kick <- struct{}{}:
			default:
			}
		}
	})
	outbox := i.outbox
	go func() {
		defer close(done)
		next := time.NewTimer(outboxFirst)
		defer next.Stop()
		for {
			select {
			case <-stop:
				return
			case <-kick:
			case <-next.C:
				next.Reset(outboxEvery)
			}
			a.SweepSources(outbox, outboxGrace)
		}
	}()
	return func() {
		unsubscribe()
		close(stop)
		<-done
	}
}
