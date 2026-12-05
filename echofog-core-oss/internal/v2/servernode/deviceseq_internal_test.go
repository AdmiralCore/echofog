package servernode

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// A server numbers a new device list above the last one and at least by the time of issue, so a
// peer that holds the list of a lost profile takes the new one.
func TestServerDeviceListSeqIsAboveTheLastAndTheClock(t *testing.T) {
	account, err := identity.FromMnemonic("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", "")
	if err != nil {
		t.Fatal(err)
	}
	defer account.Destroy()
	device, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer device.Destroy()
	now := time.Now()
	clock := uint64(now.Unix())
	verified := func(raw []byte) *objects.DeviceList {
		dl, err := objects.VerifyDeviceList(raw, now)
		if err != nil {
			t.Fatal(err)
		}
		return dl
	}
	// what a peer still holds: the list of the lost server, renewed a few times by count
	lost, err := account.SealSingleDeviceList(device, 7, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	book := objects.NewCardBookAt(func() time.Time { return now })
	if err := book.AddDeviceList(verified(lost)); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ saved, want uint64 }{{0, clock}, {3, clock}, {clock + 1000, clock + 1001}} {
		idf := &identityFile{CreatedAt: now.Unix(), DeviceListSeq: c.saved}
		raw, changed, err := sealDeviceList(account, device, idf, now)
		if err != nil || !changed {
			t.Fatalf("saved %d: %v, changed %v", c.saved, err, changed)
		}
		dl := verified(raw)
		if dl.Env.Seq != c.want || idf.DeviceListSeq != c.want {
			t.Fatalf("saved %d: sealed %d, kept %d, want %d", c.saved, dl.Env.Seq, idf.DeviceListSeq, c.want)
		}
		if err := book.AddDeviceList(dl); err != nil {
			t.Fatal(err)
		}
		if got := book.DeviceList(dl.NodeID).Env.Seq; got != c.want {
			t.Fatalf("saved %d: the peer keeps %d", c.saved, got)
		}
	}
}

// The first list of a new profile is numbered by the clock too: nothing says no list of the
// account was ever published.
func TestServerFirstDeviceListSeqIsTheClock(t *testing.T) {
	dir := t.TempDir() + "/node"
	before := uint64(time.Now().Unix())
	cfg := DefaultConfig()
	cfg.Listen = []ListenSpec{{Suite: "noise3", Bind: "127.0.0.1:41999", Advertise: "127.0.0.1"}}
	if _, err := Init(dir, cfg); err != nil {
		t.Fatal(err)
	}
	idf, err := loadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if idf.DeviceListSeq < before {
		t.Fatalf("seq %d of a new profile is below the clock %d", idf.DeviceListSeq, before)
	}
}
