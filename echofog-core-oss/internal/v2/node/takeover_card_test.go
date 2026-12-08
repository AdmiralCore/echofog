package node_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// v2.4: whoever the new device meets gets the takeover list in the first frame, without a restart: the card of every
// session, in either direction, holds it from the takeover on.
func TestTheCardCarriesTheTakeoverListAtOnce(t *testing.T) {
	w := newRevokeWorld(t)
	e := w.another(node.RestoredKey)
	carried := func() *objects.DeviceList {
		t.Helper()
		raw, ok := e.rt.Cards().Own(objects.ScopePeer)
		if !ok {
			t.Fatal("no card")
		}
		c, err := objects.VerifyCard(raw, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		dl, err := objects.VerifyKeptDeviceList(c.Body.GetDevices())
		if err != nil {
			t.Fatal(err)
		}
		return dl
	}
	if carried().ResetSeq() != 0 {
		t.Fatal("a takeover before the takeover")
	}
	if err := e.rt.ResetDevices(); err != nil {
		t.Fatal(err)
	}
	if dl := carried(); dl.ResetSeq() == 0 || dl.By() == nil || !dl.Contains(e.device.Public()) {
		t.Fatalf("the card still holds the list from before: reset %d", dl.ResetSeq())
	}
}
