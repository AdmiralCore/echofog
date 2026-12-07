package mobile

import (
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// GUEST-BOOTSTRAP: the package of a link carries the root of the account, so the phone sends it only after its host proved who
// holds it (LinkApprove). One proof serves one "yes", and not for long.
func TestWithoutTheOwnersProofThePhoneSendsNothing(t *testing.T) {
	now := time.Now()
	if err := linkOwner(now); !errors.Is(err, app.ErrLinkOwner) {
		t.Fatalf("no proof: %v", err)
	}
	LinkApprove()
	if err := linkOwner(time.Now()); err != nil {
		t.Fatalf("just proved: %v", err)
	}
	if err := linkOwner(time.Now()); !errors.Is(err, app.ErrLinkOwner) {
		t.Fatalf("one proof served twice: %v", err)
	}
	LinkApprove()
	if err := linkOwner(time.Now().Add(linkProofTerm + time.Second)); !errors.Is(err, app.ErrLinkOwner) {
		t.Fatalf("an old proof: %v", err)
	}
	if got := app.UserMessage(app.ErrLinkOwner); got != "Нужно подтвердить, что это вы" {
		t.Fatalf("the text: %q", got)
	}
}
