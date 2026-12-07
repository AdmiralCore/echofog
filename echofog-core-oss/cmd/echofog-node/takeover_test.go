package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// A node restored from the phrase signs no list until it takes the account over. A server has no screen to ask on:
// the command takes the account only with the flag that says what it does to the other devices.
func TestTakeoverCommandAfterRestore(t *testing.T) {
	home := t.TempDir()
	for _, v := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(v, home)
	}
	dir := t.TempDir()
	// loopback only: the test leaves this machine alone
	if err := os.MkdirAll(filepath.Join(dir, "v2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "v2", "node.json"), []byte(`{"listen":"`+freeAddr(t)+`","advertise":"127.0.0.1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	phrase, err := identity.NewMnemonic(12)
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"--data-dir", dir, "--password", "пароль проверки"}
	if code := restoreCmd(append(keys, "--mnemonic", phrase)); code != 0 {
		t.Fatalf("restore: %d", code)
	}
	if code := takeoverCmd(keys); code == 0 {
		t.Fatal("taken over without the flag")
	}
	if l := keptDevices(t, dir); l != nil {
		t.Fatal("a list was signed without the flag")
	}
	if code := takeoverCmd(append(keys, "--confirm-wipe-other-devices")); code != 0 {
		t.Fatalf("takeover: %d", code)
	}
	l := keptDevices(t, dir)
	if l == nil || l.list.By() == nil || !l.list.Contains(l.self) || len(l.list.Devices()) != 1 {
		t.Fatalf("no signed list of this device alone: %+v", l)
	}
	if !identity.DeviceRole(l.list, l.self).Primary {
		t.Fatal("this device is not the primary one")
	}
}

// freeAddr is a loopback address nothing listens on (a card needs a port that is not zero).
func freeAddr(t *testing.T) string {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().String()
}

type kept struct {
	list *objects.DeviceList
	self []byte
}

// keptDevices is the list the profile would hand out at its next start, if a device signed one.
func keptDevices(t *testing.T, dir string) *kept {
	t.Helper()
	n, pass, err := keyFlags{dataDir: dir, password: "пароль проверки"}.newNode()
	if err != nil {
		t.Fatal(err)
	}
	defer n.Stop()
	if err := n.Login([]byte(pass)); err != nil {
		t.Fatal(err)
	}
	key, chain, err := n.V2Master()
	if err != nil {
		t.Fatal(err)
	}
	account, err := identity.FromMaster(key, chain, identity.DefaultAccount)
	if err != nil {
		t.Fatal(err)
	}
	defer account.Destroy()
	st, err := store.Open(store.Options{Dir: store.Path(filepath.Join(dir, "v2")), Key: account.StorageKey()})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dev, err := v2api.DeviceKeys(st.Store("v2/desktop"), "device", false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := v2node.StartupDeviceList(st.Store(v2node.PublishNamespace), account, dev, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	l, err := objects.VerifyKeptDeviceList(raw)
	if err != nil {
		t.Fatal(err)
	}
	if l.By() == nil {
		return nil // the list of a device on its own, which nobody signed
	}
	return &kept{l, dev.Public()}
}
