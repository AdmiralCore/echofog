package servernode_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/servernode"
)

// A restored server is another device of an account that lives: until it takes the account over it signs no list and
// publishes none. After the takeover it starts with that list, as the primary device, not with one it made for itself.
func TestARestoredServerTakesTheAccountOver(t *testing.T) {
	first, _ := profile(t, false)
	dir := filepath.Join(t.TempDir(), "restored")
	if code, _, errs := runCLI(nil, restoreArgs(t, dir, phraseFile(t, readIdentity(t, first).Mnemonic))...); code != 0 {
		t.Fatalf("restore: %d %s", code, errs)
	}
	listed := func() (signed bool, published int) {
		t.Helper()
		srv, _ := startServer(t, dir)
		defer srv.Close(t.Context())
		l, err := objects.VerifyKeptDeviceList(servernode.CardDevices(srv))
		if err != nil {
			t.Fatal(err)
		}
		devs := servernode.Runtime(srv).AccountDevices()
		if len(devs) == 1 && (!devs[0].This || !devs[0].Primary) {
			t.Fatalf("the listed device: %+v", devs[0])
		}
		return l.By() != nil && l.ResetSeq() != 0, len(devs)
	}

	if signed, n := listed(); signed || n != 0 {
		t.Fatalf("before the takeover: signed %v, %d devices listed", signed, n)
	}
	if code, out, errs := runCLI(nil, "takeover", "--data", dir); code != 2 || !strings.Contains(out+errs, "--confirm-wipe-other-devices") {
		t.Fatalf("without the flag: %d %q %q", code, out, errs)
	}
	if _, n := listed(); n != 0 {
		t.Fatal("a list was signed without the flag")
	}
	if code, _, errs := runCLI(nil, "takeover", "--data", dir, "--confirm-wipe-other-devices"); code != 0 {
		t.Fatalf("takeover: %d %s", code, errs)
	}
	if signed, n := listed(); !signed || n != 1 {
		t.Fatalf("after the takeover: signed takeover list %v, %d devices", signed, n)
	}
	// a server set up here has a list of its own and takes nothing over
	if code, _, _ := runCLI(nil, "takeover", "--data", first, "--confirm-wipe-other-devices"); code == 0 {
		t.Fatal("a server that was not restored took the account over")
	}
}
