package node

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/identity"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	coreNode "github.com/echofog/echofog-core/pkg/node"
)

// The new device on a computer (MULTIDEVICE-2B-4): before it has an account it starts a guest, a profile of its own with a
// random password that lives for the linking only and is deleted afterwards. The guest makes the invitation, takes the letters
// of the main device in and hands the package out; the real profile is then made from the root of the package.

// ErrGuestOff reports that the guest is not running.
var ErrGuestOff = errors.New("node: no guest for a device link is running")

// guestReadyWait is how long the guest waits for a server before it gives up.
const guestReadyWait = 90 * time.Second

// linkCopyKey is where the copy of the account that came with a link waits for the first start of the real profile.
const linkCopyKey = "linkcopy"

// startGuestNode starts the node of the guest; a test looks at the guest here instead.
var startGuestNode = (*NodeApi).StartNode

// LinkGuest is the guest node of a new device.
type LinkGuest struct {
	api *NodeApi
	dir string
}

// StartLinkGuest starts the guest and returns it with the invitation text (to show as a QR and to copy). country is the
// two letters of where the person is: without it the route rules leave the entry nodes of the build unused.
func StartLinkGuest(ctx context.Context, country string) (*LinkGuest, string, error) {
	if !isCountryCode(strings.ToLower(country)) {
		return nil, "", errors.New("guest: say the country first")
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, "", err
	}
	name := "linkguest-" + hex.EncodeToString(b[:])
	cfg := GetConfiguredConfig(name)
	cfg.Protocol = config.ProtocolV2
	dir := filepath.Dir(cfg.Storage.DatabasePath)
	n := coreNode.NewNode(ctx, cfg, name)
	g := &LinkGuest{api: NewNodeApi(n), dir: dir}
	fail := func(err error) (*LinkGuest, string, error) { g.Close(); return nil, "", err }
	var pw [24]byte
	if _, err := rand.Read(pw[:]); err != nil {
		return fail(err)
	}
	if _, err := g.api.Register(hex.EncodeToString(pw[:]), ""); err != nil {
		return fail(fmt.Errorf("guest: %w", err))
	}
	if err := g.api.SetCountry(country); err != nil {
		return fail(fmt.Errorf("guest: %w", err))
	}
	if err := startGuestNode(g.api); err != nil {
		return fail(fmt.Errorf("guest: %w", err))
	}
	a := g.api.v2App()
	if a == nil {
		return fail(errors.New("guest: the node runs no protocol 2"))
	}
	// the guest needs a queue at a server for its link: the first moments of a node have none
	deadline := time.Now().Add(guestReadyWait)
	for {
		text, err := a.GuestBegin()
		if err == nil {
			return g, text, nil
		}
		if !errors.Is(err, app.ErrGuestNotReady) || time.Now().After(deadline) || ctx.Err() != nil {
			return fail(err)
		}
		time.Sleep(time.Second)
	}
}

func (g *LinkGuest) app() (*app.App, error) {
	if g == nil || g.api == nil {
		return nil, ErrGuestOff
	}
	if a := g.api.v2App(); a != nil {
		return a, nil
	}
	return nil, ErrGuestOff
}

// Code returns the six digits once the main device has answered ("" before that).
func (g *LinkGuest) Code() (string, error) {
	a, err := g.app()
	if err != nil {
		return "", err
	}
	return a.GuestCode()
}

// Matched records what the person said about the two codes.
func (g *LinkGuest) Matched(yes bool) error {
	a, err := g.app()
	if err != nil {
		return err
	}
	return a.GuestMatched(yes)
}

// Receive returns the package once it has come.
func (g *LinkGuest) Receive() (*app.LinkPackage, bool, error) {
	a, err := g.app()
	if err != nil {
		return nil, false, err
	}
	return a.GuestReceive()
}

// Close stops the guest and deletes its profile.
func (g *LinkGuest) Close() {
	if g == nil {
		return
	}
	if g.api != nil {
		if a := g.api.v2App(); a != nil {
			a.GuestEnd()
		}
		g.api.StopNode()
		g.api = nil
	}
	if g.dir != "" {
		for i := 0; i < 5; i++ { // the database may take a moment to let go of its files
			if os.RemoveAll(g.dir) == nil {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		g.dir = ""
	}
}

// seedRestored marks the profile made from a typed phrase: it signs no device list until the account's list reaches it
// or it takes the account over (objects.md §6).
func (n *NodeApi) seedRestored() error {
	st, account, err := n.openProfileStore()
	if err != nil {
		return err
	}
	defer account.Destroy()
	defer st.Close()
	return st.Store(v2node.PublishNamespace).Put([]byte(v2node.RestoredKey), []byte{1})
}

// openProfileStore opens the store of a profile that does not run; the caller closes it and destroys the account.
func (n *NodeApi) openProfileStore() (*store.Store, *identity.Account, error) {
	dir, err := n.node.V2DataDir()
	if err != nil {
		return nil, nil, err
	}
	key, chain, err := n.node.V2Master()
	if err != nil {
		return nil, nil, err
	}
	account, err := identity.FromMaster(key, chain, identity.DefaultAccount)
	zero(key)
	zero(chain)
	if err != nil {
		return nil, nil, err
	}
	prof := v2node.DefaultProfile(v2node.PlatformDesktop)
	st, err := store.Open(store.Options{Dir: store.Path(dir), Key: account.StorageKey(), MemCapMB: prof.MemCapMB, Log: n.Logger})
	if err != nil {
		account.Destroy()
		return nil, nil, err
	}
	return st, account, nil
}

// SeedLinked prepares the first start of a profile that was made from a root of a link: the device key of the invitation (the key
// the main device listed), the signed list that names it, and the copy of the account, which is applied once the node runs. It
// opens the store of the profile for this alone and closes it again.
func (n *NodeApi) SeedLinked(pk *app.LinkPackage) error {
	if pk == nil || len(pk.Device) != 96 || len(pk.List) == 0 {
		return errors.New("the package of the link is incomplete")
	}
	st, account, err := n.openProfileStore()
	if err != nil {
		return err
	}
	defer account.Destroy()
	defer st.Close()
	dev := st.Store(v2DeviceNS)
	if _, err := dev.Get([]byte(v2DeviceKey)); err == nil {
		return errors.New("this profile has a device key already")
	}
	if err := dev.Put([]byte(v2DeviceKey), pk.Device); err != nil {
		return err
	}
	if err := st.Store(v2node.PublishNamespace).Put([]byte(v2node.DeviceListKey), pk.List); err != nil {
		return err
	}
	if err := st.Store(v2node.PublishNamespace).Put([]byte(v2node.LinkedKey), []byte{1}); err != nil {
		return err
	}
	if len(pk.Card) > 0 {
		if err := st.Store(v2node.OwnDevicesNamespace).Put([]byte(v2node.OwnCardSeedKey), pk.Card); err != nil {
			return err
		}
	}
	// a linked device never writes in lane 0, whatever its list says later (services.md §10.1)
	if err := st.Store(v2api.DeviceLaneNS).Put([]byte(v2api.DeviceLaneKey), []byte{0}); err != nil {
		return err
	}
	if len(pk.Copy) > 0 {
		return dev.Put([]byte(linkCopyKey), pk.Copy)
	}
	return nil
}

// applyLinkCopy takes the copy that came with a link in, once the app runs, and deletes it (also when it cannot be read: a copy
// that cannot be applied once will not be, and it must not stay on disk).
func (n *NodeApi) applyLinkCopy(ctx context.Context, s *v2Stack) {
	kv := s.st.Store(v2DeviceNS)
	raw, err := kv.Get([]byte(linkCopyKey))
	if err != nil || len(raw) == 0 {
		return
	}
	_ = kv.Delete([]byte(linkCopyKey))
	if _, err := s.ap.ImportAccountPlain(ctx, raw); err != nil && n.Logger != nil {
		n.Logger.Warn("link: the copy of the account was not taken in", "err", err)
	}
	for i := range raw {
		raw[i] = 0
	}
}
