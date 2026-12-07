package app_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/soaktest"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// A day of a group and its window: a member comes in and leaves, messages are written, synced and
// deleted, and the window subscribes, lists, opens and closes. Run by name: go test -run LeakSoak.
func TestLeakSoakGroupsAndWindow(t *testing.T) {
	soaktest.Only(t)
	ctx := context.Background()
	// the logs and the apps keep their data in the real store, as on a device: what is written is not what is weighed
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sk := secret.New(key)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: sk, MemCapMB: 64})
	if err != nil {
		t.Fatal(err)
	}
	spaces := 0
	next := func(what string) store.KV {
		spaces++
		return st.Store(fmt.Sprintf("soak/%s/%d", what, spaces))
	}
	groupLogStore = func(store.KV) store.KV { return next("log") }
	groupWorldConfig = func(c *app.Config) { c.Store = next("app") }
	t.Cleanup(func() {
		groupLogStore = func(kv store.KV) store.KV { return kv }
		groupWorldConfig = nil
		_ = st.Close()
		sk.Destroy()
	})
	w, ns, group := team(t, 3)
	for _, n := range ns {
		if err := n.app.Start(ctx); err != nil {
			t.Fatal(err)
		}
	}
	owner, member, guest := ns[0], ns[1], ns[2]
	if err := guest.app.LeaveGroup(ctx, group); err != nil {
		t.Fatal(err)
	}
	w.drain()
	ref := gref(group, "")
	sent, deleted, joins, told := 0, 0, 0, 0
	soaktest.Day(t, func(h int) {
		w.clk.off.Add(int64(time.Hour))
		// the guest comes in and leaves again
		inv, err := owner.app.GroupInviteCreate(ctx, group, app.InviteSpec{TTL: time.Hour})
		if err != nil {
			t.Fatalf("hour %d: invite: %v", h, err)
		}
		if _, err := guest.app.JoinGroup(ctx, inv.Link); err != nil {
			t.Fatalf("hour %d: join: %v", h, err)
		}
		w.drain()
		joins++
		// the window is opened: it subscribes, lists, reads the chat, and is closed
		for range 10 {
			cancel := owner.app.Subscribe(func(app.Notice) { told++ })
			if _, err := owner.app.Conversations(); err != nil {
				t.Fatal(err)
			}
			if _, err := owner.app.ChatHistory(ctx, ref, "", 50); err != nil {
				t.Fatal(err)
			}
			cancel()
		}
		// eight messages of the hour, a quarter of them deleted
		for i := range 8 {
			from := ns[i%2]
			m, err := from.app.ChatSend(ctx, ref, app.SendReq{Text: fmt.Sprintf("hour %d message %d", h, i)})
			if err != nil {
				t.Fatalf("hour %d: send: %v", h, err)
			}
			sent++
			w.drain()
			if i%4 == 3 {
				if err := from.app.ChatDelete(ctx, ref, m.ID); err != nil {
					t.Fatalf("hour %d: delete: %v", h, err)
				}
				deleted++
				w.drain()
			}
		}
		if _, err := member.app.ChatHistory(ctx, ref, "", 50); err != nil {
			t.Fatal(err)
		}
		if err := guest.app.LeaveGroup(ctx, group); err != nil {
			t.Fatalf("hour %d: leave: %v", h, err)
		}
		w.drain()
		w.mu.Lock()
		w.sentLog = nil // the test's own record is not what is weighed
		w.mu.Unlock()
	},
		// the store: its tables and its block cache, which fills up to its fixed size
		"github.com/dgraph-io/",
		// who left and what of theirs had been seen: part of the group's history, kept with it
		"convlog.(*members).")
	t.Logf("done: %d joins and leaves, %d messages, %d deleted", joins, sent, deleted)
}
