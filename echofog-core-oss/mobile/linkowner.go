package mobile

import (
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// linkProofTerm is how long a proof of the owner waits for its "yes".
const linkProofTerm = 30 * time.Second

// linkProof is when the last proof stops counting, in Unix nanoseconds; 0: there is none.
var linkProof atomic.Int64

// LinkApprove is for the host alone (the page cannot call it): the person at the phone has just proved to the system that the
// phone is theirs, or has accepted that it has no screen lock. The next "yes" of a device link may send the package.
func LinkApprove() { linkProof.Store(time.Now().Add(linkProofTerm).UnixNano()) }

// linkOwner takes the proof for one "yes" (app.Config.LinkAuth).
func linkOwner(now time.Time) error {
	if until := linkProof.Swap(0); until == 0 || now.UnixNano() > until {
		return app.ErrLinkOwner
	}
	return nil
}
