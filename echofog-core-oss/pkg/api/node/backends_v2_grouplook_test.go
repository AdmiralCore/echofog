package node

import (
	"encoding/base64"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// Two desktops over their real runtimes: the owner publishes the look of a space; the member reads it and the
// screen of the member is told; the member without the right is refused and nothing changes; the owner takes
// the look away.
func TestV2GroupLookTwoDesktops(t *testing.T) {
	a, b := newV2Pair(t)
	befriend(t, a, b)
	g, err := a.api.CreateGroup("Команда", "рабочий чат", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "both are in the space", func() bool {
		for _, p := range []*v2Peer{a, b} {
			ms, err := p.api.ListGroupMembers(g.ID)
			if err != nil || len(ms) != 2 {
				return false
			}
		}
		return true
	})
	var mu sync.Mutex
	told := 0
	b.api.SubscribeGroupEvents(func(ev GroupEvent) {
		if ev.Kind == "look" && ev.GroupID == g.ID {
			mu.Lock()
			told++
			mu.Unlock()
		}
	})

	l, err := b.api.GroupLook(g.ID)
	require.NoError(t, err)
	require.Empty(t, l.Preset, "a new space has no look")

	const preset = `{"v":1,"name":"Ночь","look":{"theme":"night"}}`
	fid := strings.Repeat("cd", 16)
	require.NoError(t, a.api.SetGroupLook(g.ID, preset, fid))
	require.Eventually(t, func() bool {
		l, err := b.api.GroupLook(g.ID)
		return err == nil && l.Preset == preset && l.Fid == fid && l.By != "" && l.At != 0
	}, 5*time.Second, 50*time.Millisecond, "the member reads the look within 5 s")
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return told > 0 },
		5*time.Second, 50*time.Millisecond, "the screen of the member is told")

	err = b.api.SetGroupLook(g.ID, `{"v":1,"name":"чужое"}`, "")
	require.Error(t, err)
	require.Equal(t, v2Err(app.ErrNoRight).Error(), err.Error(), "the refusal is the one about rights")
	for _, p := range []*v2Peer{a, b} {
		l, err := p.api.GroupLook(g.ID)
		require.NoError(t, err)
		require.Equal(t, preset, l.Preset)
	}

	require.NoError(t, a.api.SetGroupLook(g.ID, "", ""))
	require.Eventually(t, func() bool {
		l, err := b.api.GroupLook(g.ID)
		return err == nil && l.Preset == ""
	}, 5*time.Second, 50*time.Millisecond, "an empty preset takes the look away")
}

// The media of a look over two desktops: put by the owner, given to a member as base64 once it has arrived, only for
// the file the look names now; the member without the right cannot put one.
func TestV2GroupLookFileTwoDesktops(t *testing.T) {
	a, b := newV2Pair(t)
	befriend(t, a, b)
	g, err := a.api.CreateGroup("Команда", "", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "both are in the space", func() bool {
		for _, p := range []*v2Peer{a, b} {
			ms, err := p.api.ListGroupMembers(g.ID)
			if err != nil || len(ms) != 2 {
				return false
			}
		}
		return true
	})
	var evMu sync.Mutex
	messageEvents := 0
	b.api.SubscribeGroupEvents(func(ev GroupEvent) {
		if ev.Kind == "message" && ev.GroupID == g.ID {
			evMu.Lock()
			messageEvents++
			evMu.Unlock()
		}
	})
	pic := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, make([]byte, 3000)...)
	b64 := base64.StdEncoding.EncodeToString(pic)

	_, err = b.api.PutGroupLookFile(g.ID, "фон.png", b64)
	require.Error(t, err)
	require.Equal(t, v2Err(app.ErrNoRight).Error(), err.Error(), "a member without the right")
	_, err = a.api.PutGroupLookFile(g.ID, "фон.txt", base64.StdEncoding.EncodeToString([]byte("текст")))
	require.Equal(t, v2Err(app.ErrBadFile).Error(), err.Error(), "not a picture")
	_, err = a.api.PutGroupLookFile(g.ID, "фон.png", "это не base64!")
	require.Error(t, err, "not base64")

	fid, err := a.api.PutGroupLookFile(g.ID, "фон.png", b64)
	require.NoError(t, err)
	require.Len(t, fid, 32)
	got, err := a.api.GetGroupLookFile(g.ID, fid)
	require.Error(t, err, "a file the look does not name yet")
	require.Empty(t, got)
	require.NoError(t, a.api.SetGroupLook(g.ID, `{"v":1}`, fid))
	got, err = a.api.GetGroupLookFile(g.ID, fid)
	require.NoError(t, err)
	require.Equal(t, b64, got, "the owner reads its own file")

	require.Eventually(t, func() bool {
		got, err := b.api.GetGroupLookFile(g.ID, fid)
		return err == nil && got == b64
	}, 20*time.Second, 100*time.Millisecond, "the member gets the file through the files of the group")
	// the media message is a service message: no "message" event, the mark in the DTO, no unread, not the last one
	evMu.Lock()
	require.Zero(t, messageEvents, "no notification for the media of the look")
	evMu.Unlock()
	page, err := b.api.ChatHistory(ChatRef{Kind: "group", ID: g.ID}, "", 50)
	require.NoError(t, err)
	marked := 0
	for _, m := range page.Messages {
		if m.Silent {
			marked++
		}
	}
	require.Equal(t, 1, marked, "the message carries the mark for the screen")
	_, err = b.api.GetGroupLookFile(g.ID, strings.Repeat("ab", 16))
	require.Equal(t, v2Err(app.ErrLookFile).Error(), err.Error(), "a file the look does not name")
}
