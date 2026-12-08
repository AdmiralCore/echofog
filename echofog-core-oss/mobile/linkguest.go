package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// A phone that is a new device of an account (MULTIDEVICE-2B-5). Before it has an account it runs a guest node: a throwaway
// account in a directory of its own that lives for the linking only. The guest makes the invitation, takes the letters of the
// main device in and hands the package out; then the guest is stopped and deleted, and the real profile is made from the root
// (CreateLinkedAccount) together with what must be there at its first start: the key of the invitation as the device key, the
// signed list that names it, and the copy of the account (a sealed file, taken in once).

const (
	linkSeedFile    = "linkseed.sealed"
	linkSeedEntropy = "echofog/mobile/identity/link-seed/v1"
	linkCopyKey     = "linkcopy"
)

// ErrNoGuest reports a guest call while no guest runs.
var ErrNoGuest = errors.New("mobile: no guest for a device link runs")

type linkSeed struct {
	Device []byte `json:"device"`
	List   []byte `json:"list"`
	Copy   []byte `json:"copy,omitempty"`
	Card   []byte `json:"card,omitempty"`
	// Entries is the entry-node list of the guest as it is stored: the profile starts with the nodes the person gave it
	Entries []byte `json:"entries,omitempty"`
	// Country is the country the person said to the guest, for the first start of the profile
	Country string `json:"country,omitempty"`
}

func guestApp() (*app.App, error) {
	mu.Lock()
	i := cur
	mu.Unlock()
	if i == nil || i.app == nil {
		return nil, ErrNoGuest
	}
	return i.app, nil
}

// guestText is the invitation of the running guest ("" when none is made yet).
var guestText string

// LinkGuestStart starts the guest in guestDir (a directory that is deleted first and again at the end). No node may run. The
// invitation comes from LinkGuestInvitation once the guest has found a server.
func LinkGuestStart(guestDir string, cb Callbacks) error {
	if guestDir == "" {
		return errors.New("mobile: no directory for the guest")
	}
	if err := os.RemoveAll(guestDir); err != nil {
		return err
	}
	cfg, err := json.Marshal(config{DataDir: guestDir, Ephemeral: true})
	if err != nil {
		return err
	}
	mu.Lock()
	guestText = ""
	mu.Unlock()
	if err := Start(string(cfg), cb, nil); err != nil {
		_ = os.RemoveAll(guestDir)
		return err
	}
	return nil
}

// LinkGuestAddEntry gives the running guest an entry node of the person's own (the same line as in Settings): for a
// build with no official list, or when the listed nodes cannot be reached.
func LinkGuestAddEntry(line string) error {
	mu.Lock()
	i := cur
	mu.Unlock()
	if i == nil || i.app == nil || i.boot == nil {
		return ErrNoGuest
	}
	return i.addBootstrapNode(strings.TrimSpace(line))
}

// SetCountryHint tells the running node the country the telephony of the phone names.
func SetCountryHint(cc string) {
	mu.Lock()
	i := cur
	mu.Unlock()
	if i != nil && i.rt != nil {
		i.rt.SetCountryHint(cc)
	}
}

// LinkGuestSetCountry tells the running guest the country of the person, as the first start asks for it: without
// one the route rules leave the entry nodes of the build unused.
func LinkGuestSetCountry(choice string) error {
	mu.Lock()
	i := cur
	mu.Unlock()
	if i == nil || i.app == nil || i.entry == nil {
		return ErrNoGuest
	}
	return i.setCountry(choice)
}

// guestCountry is the country the running guest was told, "" when none.
func guestCountry() string {
	mu.Lock()
	i := cur
	mu.Unlock()
	if i == nil || i.store == nil {
		return ""
	}
	choice, err := i.chosenCountry()
	if err != nil {
		return ""
	}
	return choice
}

// guestEntries is the stored entry list of the running guest, nil when it has none.
func guestEntries() []byte {
	mu.Lock()
	i := cur
	mu.Unlock()
	if i == nil || i.store == nil {
		return nil
	}
	raw, err := i.store.Store(mobileNS).Get([]byte(entriesKey))
	if err != nil {
		return nil
	}
	return append([]byte(nil), raw...)
}

// LinkGuestInvitation returns the text of the invitation, or "" while the guest has no queue at a server yet (ask again in a
// moment). The same text comes back on every later call.
func LinkGuestInvitation() (string, error) {
	mu.Lock()
	text := guestText
	mu.Unlock()
	if text != "" {
		return text, nil
	}
	a, err := guestApp()
	if err != nil {
		return "", err
	}
	text, err = a.GuestBegin()
	if errors.Is(err, app.ErrGuestNotReady) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	mu.Lock()
	guestText = text
	mu.Unlock()
	return text, nil
}

// LinkGuestCode returns the six digits once the main device has answered ("" before that).
func LinkGuestCode() (string, error) {
	a, err := guestApp()
	if err != nil {
		return "", err
	}
	return a.GuestCode()
}

// LinkGuestMatched records what the person said about the two codes ("no" ends the link).
func LinkGuestMatched(yes bool) error {
	a, err := guestApp()
	if err != nil {
		return err
	}
	return a.GuestMatched(yes)
}

// LinkGuestReceive asks for the package. It returns "" while it has not come, and "copy" or "nocopy" once the profile of dataDir is
// made from it (the guest is gone by then): "nocopy" when the copy of the account did not fit, so that contacts and spaces come later.
func LinkGuestReceive(dataDir, guestDir string, ss SecretStore) (string, error) {
	a, err := guestApp()
	if err != nil {
		return "", err
	}
	pk, ok, err := a.GuestReceive()
	if err != nil || !ok {
		return "", err
	}
	defer wipePackage(pk)
	entries, country := guestEntries(), guestCountry()
	_ = Stop()
	mu.Lock()
	guestText = ""
	mu.Unlock()
	_ = os.RemoveAll(guestDir)
	if err := makeLinkedProfile(dataDir, pk, entries, country, ss); err != nil {
		return "", err
	}
	if len(pk.Copy) == 0 {
		return "nocopy", nil
	}
	return "copy", nil
}

// LinkGuestCancel stops the guest and deletes its directory.
func LinkGuestCancel(guestDir string) {
	_ = Stop()
	mu.Lock()
	guestText = ""
	mu.Unlock()
	if guestDir != "" {
		_ = os.RemoveAll(guestDir)
	}
}

func wipePackage(pk *app.LinkPackage) {
	for _, b := range [][]byte{pk.Root, pk.Copy, pk.List, pk.Device, pk.Card} {
		for i := range b {
			b[i] = 0
		}
	}
}

// makeLinkedProfile seals the root as the account of dataDir and keeps the rest of the package for the first start.
func makeLinkedProfile(dataDir string, pk *app.LinkPackage, entries []byte, country string, ss SecretStore) error {
	if len(pk.Device) != 96 || len(pk.List) == 0 {
		return errors.New("mobile: the package of the link is incomplete")
	}
	if err := CreateLinkedAccount(dataDir, append([]byte(nil), pk.Root...), ss); err != nil {
		return err
	}
	plain, err := json.Marshal(linkSeed{Device: pk.Device, List: pk.List, Copy: pk.Copy, Card: pk.Card, Entries: entries, Country: country})
	if err != nil {
		return err
	}
	defer func() {
		for i := range plain {
			plain[i] = 0
		}
	}()
	blob, err := ss.Wrap(plain, []byte(linkSeedEntropy))
	if err != nil {
		return fmt.Errorf("mobile: the keystore did not seal the link: %w", err)
	}
	return writeSealedFile(dataDir, linkSeedFile, blob)
}

// applyLinkSeed puts what a link left for the first start into the store of the profile, once: the device key of the invitation,
// the signed list that names it, and (for the node to take in when it runs) the copy of the account.
func applyLinkSeed(dataDir string, ss SecretStore, st *store.Store) error {
	path := filepath.Join(dataDir, linkSeedFile)
	blob, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || ss == nil {
		return nil
	}
	if err != nil {
		return err
	}
	plain, err := ss.Unwrap(blob, []byte(linkSeedEntropy))
	if err != nil {
		return fmt.Errorf("mobile: the keystore did not open the link: %w", err)
	}
	defer func() {
		for i := range plain {
			plain[i] = 0
		}
	}()
	var seed linkSeed
	if err := json.Unmarshal(plain, &seed); err != nil {
		return err
	}
	dev := st.Store(deviceNS)
	if _, err := dev.Get([]byte(deviceKey)); err != nil { // a device key that is there stays
		if err := dev.Put([]byte(deviceKey), seed.Device); err != nil {
			return err
		}
	}
	if err := st.Store(node.PublishNamespace).Put([]byte(node.DeviceListKey), seed.List); err != nil {
		return err
	}
	if err := st.Store(node.PublishNamespace).Put([]byte(node.LinkedKey), []byte{1}); err != nil {
		return err
	}
	if len(seed.Card) > 0 {
		if err := st.Store(node.OwnDevicesNamespace).Put([]byte(node.OwnCardSeedKey), seed.Card); err != nil {
			return err
		}
	}
	if len(seed.Entries) > 0 {
		kv := st.Store(mobileNS)
		if _, err := kv.Get([]byte(entriesKey)); err != nil { // entries that are there stay
			if err := kv.Put([]byte(entriesKey), seed.Entries); err != nil {
				return err
			}
		}
	}
	if seed.Country != "" {
		host := phoneHost{st.Store(mobileNS)}
		have, err := host.Country()
		if err != nil {
			return err
		}
		if have == "" { // a choice that is there stays
			if err := host.KeepCountry(seed.Country); err != nil {
				return err
			}
		}
	}
	if len(seed.Copy) > 0 {
		if err := dev.Put([]byte(linkCopyKey), seed.Copy); err != nil {
			return err
		}
	}
	return os.Remove(path)
}

// takeLinkCopy takes the copy that came with a link into the running node, once; it is deleted also when it cannot be applied.
func (i *instance) takeLinkCopy() {
	kv := i.store.Store(deviceNS)
	raw, err := kv.Get([]byte(linkCopyKey))
	if err != nil || len(raw) == 0 {
		return
	}
	_ = kv.Delete([]byte(linkCopyKey))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _ = i.app.ImportAccountPlain(ctx, raw)
	for j := range raw {
		raw[j] = 0
	}
}
