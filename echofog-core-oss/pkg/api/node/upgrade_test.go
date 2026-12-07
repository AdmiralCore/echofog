package node

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/identity"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/stretchr/testify/require"
)

// testdata/upgrade-v2full4.tar.gz holds two profiles (a and b, passwords "пароль-a" and "пароль-b") written
// by the build v2-full-4 (e3ffa40b): they are contacts, have a personal chat, a file and a group, and a
// has one letter waiting for b, who was off. Nothing in them is anybody's own.
func unpackFixture(t *testing.T) string {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "upgrade-v2full4.tar.gz"))
	require.NoError(t, err)
	defer f.Close()
	zr, err := gzip.NewReader(f)
	require.NoError(t, err)
	root := t.TempDir()
	for tr := tar.NewReader(zr); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return root
		}
		require.NoError(t, err)
		require.True(t, filepath.IsLocal(h.Name), h.Name)
		path := filepath.Join(root, h.Name)
		if h.FileInfo().IsDir() {
			require.NoError(t, os.MkdirAll(path, 0o700))
			continue
		}
		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, body, 0o600))
	}
}

// waitingLetters is what the chat service finds to send in the stopped profile. The service is only made, never run:
// a run gives a letter up a week after it was written, and the fixture does not grow younger.
func waitingLetters(t *testing.T, api *NodeApi) int {
	t.Helper()
	key, chain, err := api.node.V2Master()
	require.NoError(t, err)
	account, err := identity.FromMaster(key, chain, identity.DefaultAccount)
	require.NoError(t, err)
	defer account.Destroy()
	dir, err := api.node.V2DataDir()
	require.NoError(t, err)
	st, err := store.Open(store.Options{Dir: store.Path(dir), Key: account.StorageKey()})
	require.NoError(t, err)
	defer func() { require.NoError(t, st.Close()) }()
	svc, err := chat.NewService(chat.ServiceConfig{Crypto: noCrypto{}, Dir: noDirectory{}, Link: noLink{},
		Store: st.Store(v2node.ChatNamespace), Now: time.Now})
	require.NoError(t, err)
	return svc.Stats().Outbox
}

type noCrypto struct{ chat.Crypto }
type noDirectory struct{ chat.Directory }
type noLink struct{ chat.Link }

func dialAgain(t *testing.T, a, b *v2Peer) {
	t.Helper()
	d := v2MemDialer{rt: a.rt, peer: b.queue, onPair: a.trackPair}
	// b's card of today: the one the fixture holds lives a week
	var card *objects.Card
	for _, rec := range b.rt.OwnRecords() {
		if c, err := objects.VerifyCard(rec, time.Now()); err == nil {
			card = c
		}
	}
	_, _, err := d.Session(context.Background(), b.rt.Self().DeviceID, v2node.DialOpt{Card: card})
	require.NoError(t, err)
}

func dmTexts(t *testing.T, p *v2Peer, peer string) string {
	t.Helper()
	page, err := p.api.ChatHistory(ChatRef{Kind: "dm", ID: peer}, "", 50)
	require.NoError(t, err)
	var all []string
	for _, m := range page.Messages {
		all = append(all, m.Text)
	}
	return strings.Join(all, "\n")
}

func TestAProfileOfAnEarlierBuildOpens(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(k, home)
	}
	root := unpackFixture(t)
	open := func(name string) *v2Peer {
		return newV2PeerIn(t, name, filepath.Join(root, name), func(api *NodeApi) (string, error) {
			return "", api.Login("пароль-" + name)
		})
	}
	a, b := open("a"), open("b")
	a.other, b.other = b, a
	require.NotZero(t, waitingLetters(t, a.api), "the letter that waited is still in the outbox")
	a.start()
	b.start()

	contact := func(p *v2Peer) string {
		cs, err := p.api.GetContacts()
		require.NoError(t, err)
		require.Len(t, cs, 1)
		return cs[0].PeerID
	}
	aSeesB, bSeesA := contact(a), contact(b)

	history := dmTexts(t, a, aSeesB)
	for _, want := range []string{"привет через v2", "ответ", "ждёт отправки"} {
		require.Contains(t, history, want)
	}
	require.Contains(t, dmTexts(t, b, bSeesA), "привет через v2")

	groups, err := a.api.ListGroups()
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Equal(t, "Команда", groups[0].Title)
	require.Equal(t, 2, groups[0].Members)
	msgs, err := a.api.GetGroupMessages(groups[0].ID, 50)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)
	require.Equal(t, "в группе", msgs[len(msgs)-1].Text)

	files, err := a.api.ListFileTransfers(aSeesB)
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "done", files[0].State)

	// the in-memory test network has no addresses to dial: the test opens the connection itself
	dialAgain(t, a, b)

	// the keys and the sessions still work, both ways
	_, err = a.api.ChatSend(ChatRef{Kind: "dm", ID: aSeesB}, SendRequest{Text: "после обновления"})
	require.NoError(t, err)
	eventually(t, "b gets a new letter", func() bool { return strings.Contains(dmTexts(t, b, bSeesA), "после обновления") })
	_, err = b.api.ChatSend(ChatRef{Kind: "dm", ID: bSeesA}, SendRequest{Text: "и обратно"})
	require.NoError(t, err)
	eventually(t, "a gets the answer", func() bool { return strings.Contains(dmTexts(t, a, aSeesB), "и обратно") })

	// a second start finds nothing to migrate
	a.api.stopV2()
	require.NoError(t, a.api.startV2())
	require.Contains(t, dmTexts(t, a, aSeesB), "ждёт отправки")
	copies, err := filepath.Glob(filepath.Join(root, "a", "v2", "*.backup-*"))
	require.NoError(t, err)
	require.Empty(t, copies, "no migration ran")
}

// The windows show their own words for this refusal: they look for "schema is newer" in the text.
func TestAProfileOfANewerBuildIsRefused(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(k, home)
	}
	root := unpackFixture(t)
	marker := filepath.Join(root, "a", "v2", "v2", "SCHEMA")
	raw, err := os.ReadFile(marker)
	require.NoError(t, err)
	binary.BigEndian.PutUint32(raw, store.Schema+1)
	require.NoError(t, os.WriteFile(marker, raw, 0o600))
	a := newV2PeerIn(t, "a", filepath.Join(root, "a"), func(api *NodeApi) (string, error) { return "", api.Login("пароль-a") })
	err = a.api.StartNode()
	require.ErrorIs(t, err, store.ErrSchemaNewer)
	require.Contains(t, err.Error(), "schema is newer")
	after, err := os.ReadFile(marker)
	require.NoError(t, err)
	require.Equal(t, raw, after)
}
