package mobile

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/pkg/dto"
)

// pairForFiles is the phone with its data folder, joined to the host, the two being contacts.
func pairForFiles(t *testing.T) (host *instance, hostHex, self, dir string, cb *appCallbacks) {
	t.Helper()
	host, line := entryHost(t)
	cb = newAppCallbacks()
	dir = t.TempDir()
	startApp(t, dir, cb, &xorStore{}, "")
	t.Cleanup(func() { _ = Stop() })
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	self = call(t, "self", "{}")["node"].(string)
	var own string
	eventually(t, "the phone has a contact link", func() bool {
		st := must[map[string]any](t, "GetAccessStatus")
		own, _ = st["link"].(string)
		return strings.HasPrefix(own, "echofog://")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	theirs, err := host.app.ContactLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := host.account.NodeID()
	hostHex = hex.EncodeToString(n[:])
	must[any](t, "AddContactByKey", theirs.URL, "Хозяин")
	if _, err := host.app.AddByLink(ctx, own); err != nil {
		t.Fatal(err)
	}
	return host, hostHex, self, dir, cb
}

// What the page is told of a transfer never names a place on the device.
func TestATransferTheScreensSeeNamesNoPath(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"source-missing", "source-missing"},
		{"expired: nobody took the file", "expired: nobody took the file"},
		{"open /data/user/0/org.echofog.android/files/files/ab.part: permission denied", "failed"},
		{`open C:\x\ab.part: denied`, "failed"},
		{"write /data/x/ab.part: no space left on device", "no space left on device"},
	} {
		got := phoneTransfer(dto.FileTransferDTO{ID: "i", Path: "/data/x/files/photo.jpg", Error: c.in})
		if got.Path != "" || got.Error != c.want || got.ID != "i" {
			t.Errorf("phoneTransfer(error %q) = %+v, want the error %q and no path", c.in, got, c.want)
		}
	}
}

// The event of a transfer carries its id and nothing else.
func TestTheEventOfATransferCarriesOnlyItsID(t *testing.T) {
	var got map[string]any
	if err := json.Unmarshal([]byte(fileEvent("0a1b")), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"source": "chat", "kind": "file.changed", "event": "file:transfer", "data": map[string]any{"id": "0a1b"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fileEvent = %v, want %v", got, want)
	}
}

// A file a contact offers is listed, taken and lands in the app's folder; neither the answers nor the events
// say where.
func TestThePhoneTakesAFileOfAContact(t *testing.T) {
	host, hostHex, self, dir, cb := pairForFiles(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	data := bytes.Repeat([]byte("echofog "), 40<<10)
	src := filepath.Join(t.TempDir(), "plans.bin")
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := host.app.SendFile(ctx, self, src); err != nil {
		t.Fatal(err)
	}
	var offered dto.FileTransferDTO
	eventually(t, "the offer is listed", func() bool {
		l := must[[]dto.FileTransferDTO](t, "ListFileTransfers", hostHex)
		if len(l) != 1 {
			return false
		}
		offered = l[0]
		return offered.State == "offered"
	})
	if offered.Name != "plans.bin" || offered.Path != "" || must[bool](t, "IsRiskyFile", offered.Name) {
		t.Fatalf("offered %+v", offered)
	}
	if taken := must[dto.FileTransferDTO](t, "AcceptFile", offered.ID); taken.Path != "" {
		t.Fatalf("AcceptFile names a path: %+v", taken)
	}
	var done dto.FileTransferDTO
	eventually(t, "the file is here", func() bool {
		l := must[[]dto.FileTransferDTO](t, "ListFileTransfers", "")
		done = l[0]
		return done.State == "done"
	})
	if done.Path != "" {
		t.Fatalf("a finished transfer names a path: %+v", done)
	}
	kept, err := filepath.Glob(filepath.Join(dir, "files", "*"))
	if err != nil || len(kept) != 1 {
		t.Fatalf("in the app's folder: %v %v", kept, err)
	}
	if got, _ := os.ReadFile(kept[0]); !bytes.Equal(got, data) {
		t.Fatal("the file differs")
	}
	eventually(t, "the screens are told of the transfer", func() bool {
		return countEvents(cb, fileEvent(offered.ID)) >= 2
	})
	for _, e := range cb.all() {
		if strings.Contains(e, "file:transfer") && (e != fileEvent(offered.ID) || strings.Contains(e, "plans")) {
			t.Fatalf("an event of a transfer: %s", e)
		}
		// the folder above the data folder is this test's own and its name is long; the data folder's own name
		// ("001", "002") turns up by chance in the hex of an id
		if strings.Contains(e, filepath.Base(filepath.Dir(dir))) {
			t.Fatalf("an event names the data folder: %s", e)
		}
	}
}

func countEvents(cb *appCallbacks, want string) (n int) {
	for _, e := range cb.all() {
		if e == want {
			n++
		}
	}
	return n
}

// Saved messages: kept, listed and removed through the names of the page (PHONE-SAVED-ALBUM-1).
func TestSavedMessagesAreKeptListedAndRemoved(t *testing.T) {
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	if l := must[[]dto.SavedMessageDTO](t, "ListSavedMessages"); len(l) != 0 {
		t.Fatalf("a new account has %+v saved", l)
	}
	saved := must[dto.SavedMessageDTO](t, "SaveMessage", dto.SavedMessageDTO{ChatID: "d:" + strings.Repeat("ab", 32), ChatName: "Друг", MsgID: "m1", Text: "заметка"})
	if saved.ID == "" || saved.Text != "заметка" {
		t.Fatalf("SaveMessage = %+v", saved)
	}
	if l := must[[]dto.SavedMessageDTO](t, "ListSavedMessages"); len(l) != 1 || l[0].ID != saved.ID {
		t.Fatalf("ListSavedMessages = %+v", l)
	}
	must[any](t, "UnsaveMessage", saved.ID)
	if l := must[[]dto.SavedMessageDTO](t, "ListSavedMessages"); len(l) != 0 {
		t.Fatalf("after UnsaveMessage: %+v", l)
	}
}
