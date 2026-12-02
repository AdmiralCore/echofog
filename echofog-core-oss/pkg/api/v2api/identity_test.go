package v2api

import (
	"strconv"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// memKV is a store namespace in memory.
type memKV struct {
	store.KV
	records map[string][]byte
}

func (k memKV) Get(key []byte) ([]byte, error) {
	if v, ok := k.records[string(key)]; ok {
		return v, nil
	}
	return nil, store.ErrNotFound
}

func (k memKV) Put(key, value []byte) error {
	k.records[string(key)] = append([]byte(nil), value...)
	return nil
}

// The number of a device list is at least the time of issue in seconds and always above the last one
// of this profile: a profile restored on an empty directory is above the lost one. The record keeps
// the name the host gave it: a desktop's and a phone's records are in place already.
func TestDeviceListSeqFollowsTheClockAndNeverGoesBack(t *testing.T) {
	const now = 1_700_000_000
	const key = "a-hosts-own-name"
	for name, tc := range map[string]struct {
		stored string
		now    int64
		want   uint64
	}{
		"a new or restored profile":         {"", now, now},
		"a profile that counted from one":   {"41", now, now},
		"a second start in the same second": {strconv.Itoa(now), now, now + 1},
		"the clock went back":               {strconv.Itoa(now + 500), now, now + 501},
		"a later start":                     {strconv.Itoa(now), now + 60, now + 60},
	} {
		kv := memKV{records: map[string][]byte{}}
		if tc.stored != "" {
			kv.records[key] = []byte(tc.stored)
		}
		got, err := NextDeviceListSeq(kv, key, time.Unix(tc.now, 0))
		if err != nil || got != tc.want {
			t.Errorf("%s: %d %v, want %d", name, got, err, tc.want)
		}
		if kept := string(kv.records[key]); kept != strconv.FormatUint(tc.want, 10) {
			t.Errorf("%s: kept %q", name, kept)
		}
		if len(kv.records) != 1 {
			t.Errorf("%s: more than the one record: %d", name, len(kv.records))
		}
	}
}

// Device keys are made once and kept under the host's own name; an ephemeral node keeps nothing.
func TestDeviceKeysAreKeptUnderTheHostsName(t *testing.T) {
	kv := memKV{records: map[string][]byte{}}
	first, err := DeviceKeys(kv, "keys-name", false)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Destroy()
	if raw := kv.records["keys-name"]; len(raw) != 96 || len(kv.records) != 1 {
		t.Fatalf("records: %d, the keys are %d bytes", len(kv.records), len(raw))
	}
	again, err := DeviceKeys(kv, "keys-name", false)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Destroy()
	if first.ID() != again.ID() {
		t.Fatal("a second start is another device")
	}

	fresh := memKV{records: map[string][]byte{}}
	eph, err := DeviceKeys(fresh, "keys-name", true)
	if err != nil {
		t.Fatal(err)
	}
	defer eph.Destroy()
	if len(fresh.records) != 0 {
		t.Fatalf("an ephemeral node kept %d records", len(fresh.records))
	}
}

func TestAccountPubIsTheKeyBehindTheKindByte(t *testing.T) {
	pub := make([]byte, 33)
	pub[0] = 1
	for i := 1; i < 33; i++ {
		pub[i] = byte(i)
	}
	got, ok := AccountPub(pub)
	if !ok || got[0] != 1 || got[31] != 32 {
		t.Fatalf("AccountPub = %v %v", got, ok)
	}
	if _, ok := AccountPub(pub[:32]); ok {
		t.Fatal("a short key is taken")
	}
}
