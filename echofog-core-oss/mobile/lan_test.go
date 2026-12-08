package mobile

import (
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// wifiCallbacks is a phone on a Wi-Fi network that cannot be remembered.
type wifiCallbacks struct {
	appCallbacks
	bound atomic.Int32
}

func (w *wifiCallbacks) NearbyNetwork() string {
	return `{"id":"tmp:cafe","name":"wlan0","index":1,"address":"192.168.77.2","prefix":24}`
}
func (w *wifiCallbacks) BindNearby(int) error { w.bound.Add(1); return nil }

func nearbyStatus(t *testing.T) (st v2api.LANStatus) {
	t.Helper()
	out, err := Call("GetLANDiscovery", `[]`)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

// auto-lan.md §8.2: the network is the one the host names, a mark of it makes it the user's own, its sockets go
// through the host's binding, and the app off screen is on no network. That nothing is opened without a mark is
// tested with the shared rules (v2api): with no contacts, as here, the feature opens nothing at all.
func TestNearbyContactsOfThePhone(t *testing.T) {
	cb := &wifiCallbacks{appCallbacks: *newAppCallbacks()}
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer Stop()

	if st := nearbyStatus(t); st.Network != "other" || !st.Temporary || st.Mode != "auto" {
		t.Fatalf("before the mark: %+v", st)
	}
	if _, err := Call("SetLANNetwork", `[true]`); err != nil {
		t.Fatal(err)
	}
	if n := cb.bound.Load(); n != 0 {
		t.Fatalf("%d sockets with nobody to look for", n)
	}
	// the transport the feature was given; the address is not this machine's, so only the binding is looked at
	ifc, ok := cur.nearbyNetwork()
	if !ok {
		t.Fatal("no network")
	}
	if conn, err := cur.nearbyTransport().Open(ifc); err == nil {
		_ = conn.Close()
	}
	if cb.bound.Load() == 0 {
		t.Fatal("a socket was opened without the host's binding")
	}
	if st := nearbyStatus(t); st.Network != "own" {
		t.Fatalf("after the mark: %+v", st)
	}
	if err := Background("standby"); err != nil {
		t.Fatal(err)
	}
	if st := nearbyStatus(t); st.Network != "" {
		t.Fatalf("off screen: %+v", st)
	}
}
