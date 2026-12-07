package mobile

import (
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// 1052: the proof of a takeover is its own: the "go on" of a phone with no screen lock, which a device link accepts, is
// not one.
func TestATakeoverTakesItsOwnProof(t *testing.T) {
	LinkApprove()
	if err := takeOverOwner(time.Now()); !errors.Is(err, app.ErrLinkOwner) {
		t.Fatalf("the proof of a link: %v", err)
	}
	TakeOverApprove()
	if err := takeOverOwner(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := takeOverOwner(time.Now()); !errors.Is(err, app.ErrLinkOwner) {
		t.Fatalf("one proof, one takeover: %v", err)
	}
	TakeOverApprove()
	if err := takeOverOwner(time.Now().Add(time.Minute)); !errors.Is(err, app.ErrLinkOwner) {
		t.Fatalf("an old proof: %v", err)
	}
	_ = linkOwner(time.Now())
}
