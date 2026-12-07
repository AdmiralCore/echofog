package mobile

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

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

// auto-lan.md §8.2: no socket of nearby contacts before the user marks the network, every socket goes through
// the host's binding, and the app off screen is on no network.
func TestNearbyContactsOfThePhone(t *testing.T) {
	cb := &wifiCallbacks{appCallbacks: *newAppCallbacks()}
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer Stop()

	if st := nearbyStatus(t); st.Network != "other" || !st.Temporary || st.Mode != "auto" {
		t.Fatalf("before the mark: %+v", st)
	}
	time.Sleep(time.Second) // the first ticks
	if n := cb.bound.Load(); n != 0 {
		t.Fatalf("%d sockets on a network that is not marked", n)
	}
	if _, err := Call("SetLANNetwork", `[true]`); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); cb.bound.Load() == 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no socket on the marked network: %+v", nearbyStatus(t))
		}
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
