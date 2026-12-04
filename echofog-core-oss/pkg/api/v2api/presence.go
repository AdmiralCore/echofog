package v2api

import (
	"encoding/hex"
	"sync"
	"time"
	"weak"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// heard is when a contact's letter last reached a relay (v3 §10): memory only.
var heard sync.Map // heardKey -> unix milliseconds

type heardKey struct {
	app  weak.Pointer[app.App]
	peer [32]byte
}

// noteHeard remembers a letter of a contact; strangers are not followed.
func noteHeard(a *app.App, from [32]byte, at time.Time) {
	if a == nil || at.IsZero() || !a.IsContact(from) {
		return
	}
	k, ms := heardKey{weak.Make(a), from}, at.UnixMilli()
	if old, ok := heard.Load(k); !ok || old.(int64) < ms {
		heard.Store(k, ms)
	}
}

// lastSeen is shown for a mutual contact only: not for a request in either direction, nor a blocked one.
func lastSeen(m Messenger, e app.ConvEntry) int64 {
	a, ok := m.(*app.App)
	var peer [32]byte
	if !ok || e.Ref.Kind == app.KindGroup || e.Request || e.Asks || e.Blocked || len(e.PeerID) != 64 {
		return 0
	}
	if _, err := hex.Decode(peer[:], []byte(e.PeerID)); err != nil || !a.IsContact(peer) {
		return 0
	}
	ms, _ := heard.Load(heardKey{weak.Make(a), peer})
	v, _ := ms.(int64)
	return v
}
