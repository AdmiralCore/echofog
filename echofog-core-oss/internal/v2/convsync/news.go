package convsync

import (
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// Announcements of events and the check of an active group (services.md §11).
const (
	// AnnounceWait is how long a node waits after an announcement before it asks for the event: it
	// may be on its way in full.
	AnnounceWait = 300 * time.Millisecond

	maxHeads = convlog.MaxAnnouncedHeads

	checkEvery  = 30 * time.Second
	checkJitter = 5 * time.Second
	checkTick   = time.Second
)

// SetWindowOpen says whether the application's window is shown.
func (e *Engine) SetWindowOpen(bool) {}
