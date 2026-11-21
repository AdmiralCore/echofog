package app_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// SEC-REST-1: a deleted message takes the file this device received with it, pinned or not; a download under way
// stops and its parts go. An outgoing file (the sender's own original) is not touched.
func TestForgetReceivedFileRemovesTheCopy(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	got := receive(t, a, b, "photo.jpg", 1500)
	if err := b.app.PinFile(got.ID, true); err != nil {
		t.Fatal(err)
	}
	if !exists(got.Path) {
		t.Fatal("the received file is not on disk")
	}
	// a message of another author naming the same file removes nothing
	if err := b.app.ForgetReceivedFile(got.ID, b.hex()); err != nil || !exists(got.Path) {
		t.Fatalf("a file was removed for a message of somebody else: %v", err)
	}
	if err := b.app.ForgetReceivedFile(got.ID, a.hex()); err != nil {
		t.Fatal(err)
	}
	if exists(got.Path) {
		t.Error("the received file stayed after its message was deleted")
	}
	if st := b.state(got.ID); st.Path != "" || !st.Cleared {
		t.Errorf("record after forgetting: %+v", st)
	}
	// the sender's original is its own file
	src := filepath.Join(a.src, "photo.jpg")
	if !exists(src) {
		t.Error("the sender's original was removed")
	}
	if err := a.app.ForgetReceivedFile(got.ID, a.hex()); err != nil {
		t.Errorf("forgetting an outgoing file should be a no-op, got %v", err)
	}
}

func TestForgetReceivedFileDropsAnOfferAndItsParts(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	p, _ := a.file("big.bin", 4000)
	tr, err := a.app.SendFile(context.Background(), b.hex(), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := offerTo(t, a, b); err != nil {
		t.Fatal(err)
	}
	part := filepath.Join(b.dir, tr.ID+".part")
	writeSized(t, part, 100) // what an interrupted download leaves
	if err := b.app.ForgetReceivedFile(tr.ID, a.hex()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Error("the partial file stayed")
	}
	if st := b.state(tr.ID); st.State != app.FileCancelled {
		t.Errorf("the offer is %q, want cancelled", st.State)
	}
	if err := b.app.ForgetReceivedFile("unknown", a.hex()); err != nil {
		t.Errorf("an unknown file should be a no-op, got %v", err)
	}
}
