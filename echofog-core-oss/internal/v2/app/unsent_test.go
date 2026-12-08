package app_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// brokenChat refuses log events while broken is set.
type brokenChat struct {
	app.Chat
	broken *atomic.Bool
}

func (c brokenChat) Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error) {
	if c.broken.Load() && len(m.GetConvEvent()) > 0 {
		return [16]byte{}, errors.New("the outbox is full")
	}
	return c.Chat.Send(ctx, to, m)
}

type lines struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }

// take returns what was written since the last call.
func (l *lines) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.b.String()
	l.b.Reset()
	return s
}

// A history that cannot be handed to a newcomer, and the news of a removal that cannot be sent, are
// lines of the journal (SYNC-PAGES-1).
func TestAnEventTheAppCannotSendIsReported(t *testing.T) {
	j := &lines{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(j, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	broken := &atomic.Bool{}
	groupWorldConfig = func(c *app.Config) { c.Chat = brokenChat{c.Chat, broken} }
	t.Cleanup(func() { groupWorldConfig = nil })

	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	want := "node=" + hex.EncodeToString(bob.node[:4])
	check := func(what string) {
		t.Helper()
		got := j.take()
		for _, line := range strings.Split(got, "\n") {
			if strings.Contains(line, "level=WARN") && strings.Contains(line, "kind=event ") && strings.Contains(line, "bytes=") &&
				strings.Contains(line, "the outbox is full") && strings.Contains(line, want) {
				return
			}
		}
		t.Errorf("%s: no line about the event that was not sent:\n%s", what, got)
	}
	j.take()
	broken.Store(true)
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	check("the history handed to a newcomer")
	// the line is back: the newcomer asks again, later, and is let in
	broken.Store(false)
	w.clk.off.Add(int64(11 * time.Minute))
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	j.take()
	broken.Store(true)
	if err := alice.app.GroupRemove(ctx, g.ID, bob.nodeHex(), false); err != nil {
		t.Fatalf("GroupRemove: %v", err)
	}
	check("the news of a removal")
}
