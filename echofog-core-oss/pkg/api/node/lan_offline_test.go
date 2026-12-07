package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/mux"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/pkg/dto"
)

// netSwitch is the internet of one test stack: while it is off, nothing is dialed through the test
// dialer, and the directory answers only what it answered before, as the kept data of a node does.
type netSwitch struct {
	off  atomic.Bool
	kept sync.Map // account -> *dht.Resolved
}

type switchedDialer struct {
	links.Dialer
	s *netSwitch
}

func (d switchedDialer) Session(ctx context.Context, p v2node.DeviceID, opt v2node.DialOpt) (v2node.Peer, *mux.Session, error) {
	if d.s.off.Load() {
		return v2node.Peer{}, nil, errors.New("no internet")
	}
	return d.Dialer.Session(ctx, p, opt)
}

type switchedDir struct {
	v2TestDir
	s *netSwitch
}

func (d switchedDir) Resolve(ctx context.Context, nd [32]byte) (*dht.Resolved, error) {
	if d.s.off.Load() {
		if res, ok := d.s.kept.Load(nd); ok {
			return res.(*dht.Resolved), nil
		}
		return nil, errors.New("no internet")
	}
	res, err := d.v2TestDir.Resolve(ctx, nd)
	if err == nil {
		d.s.kept.Store(nd, res)
	}
	return res, err
}

func switched(p *v2Peer) *netSwitch {
	s := &netSwitch{}
	dial := p.api.v2h.Dialer
	p.api.v2h.Dialer = func(rt *v2node.Runtime) links.Dialer { return switchedDialer{dial(rt), s} }
	p.api.v2h.ChatDir = switchedDir{v2TestDir{p: p}, s}
	return s
}

// The internet is gone and two contacts are on one network: once the direct session of the LAN is up,
// the letter, the group message and the file that waited arrive within seconds.
func TestWithoutInternetTheDirectSessionCarriesLettersGroupsAndFiles(t *testing.T) {
	a, b := newV2Peer(t, "a"), newV2Peer(t, "b")
	a.other, b.other = b, a
	sa, sb := switched(a), switched(b)
	a.start()
	b.start()
	aSeesB, bSeesA := befriend(t, a, b)

	g, err := a.api.CreateGroup("Дом", "", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)

	var mu sync.Mutex
	incoming := map[string]dto.FileTransferDTO{}
	b.api.OnFileTransfer(func(f dto.FileTransferDTO) {
		mu.Lock()
		incoming[f.ID] = f
		mu.Unlock()
	})
	dm := func() map[string]int {
		page, err := b.api.ChatHistory(ChatRef{Kind: "dm", ID: bSeesA}, "", 50)
		require.NoError(t, err)
		n := map[string]int{}
		for _, m := range page.Messages {
			n[m.Text]++
		}
		return n
	}
	group := func() map[string]int {
		ms, _ := b.api.GetGroupMessages(g.ID, 50) // an error until the join is through: nothing yet
		n := map[string]int{}
		for _, m := range ms {
			n[m.Text]++
		}
		return n
	}
	_, err = a.api.ChatSend(ChatRef{Kind: "dm", ID: aSeesB}, SendRequest{Text: "online"})
	require.NoError(t, err)
	_, err = a.api.SendGroupMessage(g.ID, "online in the group")
	require.NoError(t, err)
	eventually(t, "online: both arrive", func() bool { return dm()["online"] == 1 && group()["online in the group"] == 1 })

	// the internet goes: every session ends, nothing is dialed, the directory is silent
	sa.off.Store(true)
	sb.off.Store(true)
	for _, p := range []*v2Peer{a, b} {
		p.pmu.Lock()
		for _, pair := range p.pairs {
			pair.Drop()
		}
		p.pmu.Unlock()
	}
	eventually(t, "no session is left", func() bool {
		for _, p := range []*v2Peer{a, b} {
			_ = p.rt.NetworkChanged(context.Background(), v2node.DialOpt{}) // drops the sessions without a path
		}
		return a.rt.LiveCount() == 0 && b.rt.LiveCount() == 0
	})

	_, err = a.api.ChatSend(ChatRef{Kind: "dm", ID: aSeesB}, SendRequest{Text: "offline"})
	require.NoError(t, err)
	_, err = a.api.SendGroupMessage(g.ID, "offline in the group")
	require.NoError(t, err)
	src := filepath.Join(t.TempDir(), "lan.bin")
	body := make([]byte, 1<<20)
	for i := range body {
		body[i] = byte(i * 11)
	}
	require.NoError(t, os.WriteFile(src, body, 0o600))
	_, err = a.api.SendFile(aSeesB, src)
	require.NoError(t, err)
	time.Sleep(3 * time.Second) // the attempts fail and their pauses grow
	require.Zero(t, dm()["offline"], "nothing arrives without a way")

	// the LAN finds the contact: the one direct session lanDial opens
	b.api.v2l.Lock()
	dev := b.api.v2s.rt.Status().Device
	b.api.v2l.Unlock()
	direct := v2MemDialer{rt: a.rt, peer: func() *v2Queue { return b.queue() }, onPair: a.trackPair}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err = direct.Session(ctx, dev, v2node.DialOpt{})
	require.NoError(t, err)

	var fileID string
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for id, f := range incoming {
			if f.State == "offered" {
				fileID = id
			}
		}
		return fileID != "" && dm()["offline"] == 1 && group()["offline in the group"] == 1
	}, 5*time.Second, 50*time.Millisecond, "dm %v, group %v", dm(), group())
	_, err = b.api.AcceptFile(fileID)
	require.NoError(t, err)
	eventually(t, "the whole file", func() bool {
		f, err := b.api.GetFileTransfer(fileID)
		return err == nil && f.State == "done"
	})
	path, err := b.api.FileTransferPath(fileID)
	require.NoError(t, err)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, body, got)

	// the internet returns: nothing arrives a second time
	sa.off.Store(false)
	sb.off.Store(false)
	time.Sleep(3 * time.Second)
	require.Equal(t, 1, dm()["offline"])
	require.Equal(t, 1, group()["offline in the group"])
}
