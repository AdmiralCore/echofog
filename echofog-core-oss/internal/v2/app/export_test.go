package app

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/files"
)

// AttOfForTest exposes the rule attOf decides an offered file in a group by, without a transfer
// record in the way: a test can ask the log itself (T11.3e-1 Т-2).
func AttOfForTest(a *App, ctx context.Context, from [32]byte, o files.Offer) (group, channel, thread string, found, ok bool) {
	pl, found, ok := a.attOf(ctx, from, o)
	return pl.group, pl.channel, pl.thread, found, ok
}

// SnapshotDoc is the content of a group snapshot, for the tests that seal and open one themselves.
type SnapshotDoc = snapshotDoc

// OpenSnapshotForTest opens a sealed snapshot.
func OpenSnapshotForTest(raw []byte, password string) (*SnapshotDoc, error) {
	return openSnapshot(raw, password)
}

// SealSnapshotForTest seals a snapshot with a password (a test without one builds its own group key
// through the app: GroupSnapshotExport).
func SealSnapshotForTest(d *SnapshotDoc, password string) ([]byte, error) {
	return sealSnapshot(d, password, nil)
}

// UnwebInviteForTest turns the web form of an invitation back into the app's.
func UnwebInviteForTest(s string) string { return unwebInvite(s) }

// SetPixelOpenLimit lowers the size above which an open space's wall needs a moderator; the returned function puts it back.
func SetPixelOpenLimit(n int) func() {
	old := pixelOpenLimit
	pixelOpenLimit = n
	return func() { pixelOpenLimit = old }
}

// SetBanAnswerWait shortens or lengthens how long a join of a banned copy waits for the maker's answer.
func SetBanAnswerWait(t testing.TB, d time.Duration) {
	old := banAnswerWait
	banAnswerWait = d
	t.Cleanup(func() { banAnswerWait = old })
}

// PublishMailAlone writes the record of a node without a way into a group, with a made-up mail part.
func PublishMailAlone(a *App, group string) {
	a.publishMail(context.Background(), mailRT{}, convlog.Group(group), a.cfg.Groups.cfg.Pub)
}

// SetLinkChannelForTest sets the channel the device link uses.
func (a *App) SetLinkChannelForTest(ch devlink.Channel) { a.cfg.LinkChannel = ch }

// SetLinkAuthForTest sets who is asked the password before the root leaves.
func (a *App) SetLinkAuthForTest(f func(string) error) { a.cfg.LinkAuth = f }

// SetLinkRootForTest sets where the device link takes the root of the key tree from.
func (a *App) SetLinkRootForTest(f func() ([]byte, error)) { a.cfg.LinkRoot = f }

// SetChatForTest sets the chat the app sends letters with.
func (a *App) SetChatForTest(c Chat) { a.cfg.Chat = c }

// LinkCodeForTest is the code of the linking that waits for an answer, "" when none does.
func (a *App) LinkCodeForTest() string {
	a.lk.mu.Lock()
	defer a.lk.mu.Unlock()
	if a.lk.cur == nil {
		return ""
	}
	return a.lk.cur.Code()
}

// CheckDisk is one look of the disk watch.
func (a *App) CheckDisk() { a.checkDisk() }

// DiskRepeatNow makes the last disk warning old enough to be said again.
func (a *App) DiskRepeatNow() {
	a.disk.mu.Lock()
	defer a.disk.mu.Unlock()
	a.disk.told = time.Time{}
}
