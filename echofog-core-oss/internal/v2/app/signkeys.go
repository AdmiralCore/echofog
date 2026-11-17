package app

// CALL-SIGN-1 stubs of the red commit: the app does not keep the signing keys members announce yet.

// SignAnnouncer is what the app asks for the `sk` of its own call and alive messages.
type SignAnnouncer interface {
	SignAnnounce(callID string) string
}

// SetSignAnnouncer sets who tells the app what `sk` to announce (nil: nothing).
func (a *App) SetSignAnnouncer(s SignAnnouncer) {}

func (a *App) noteSign(g *gcall, w *callWire, fromHex string, ts int64) {}

// SignKeyOf is the signing key a member (a node ID in hex) announced in the call, if any.
func (a *App) SignKeyOf(callID, node string) ([]byte, bool) { return nil, false }

// SetSignListener sets what runs when a member's announced signing key changes.
func (a *App) SetSignListener(f func(callID string)) {}

func (a *App) forgetSign(g *gcall, fromHex string) {}

const maxSignKeys = 512

type signKey struct {
	key [32]byte
	ts  int64
}
