package mobile

import (
	"strconv"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// seqKV is the one record nextDeviceListSeq keeps.
type seqKV struct {
	store.KV
	records map[string][]byte
}

func (k seqKV) Get(key []byte) ([]byte, error) {
	if v, ok := k.records[string(key)]; ok {
		return v, nil
	}
	return nil, store.ErrNotFound
}

func (k seqKV) Put(key, value []byte) error {
	k.records[string(key)] = append([]byte(nil), value...)
	return nil
}

// The phone numbers its device lists as the computer does (pkg/api/node, device_seq_test.go): at
// least the time of issue in seconds, and always above the last one of this profile.
func TestDeviceListSeqFollowsTheClockAndNeverGoesBack(t *testing.T) {
	const now = 1_700_000_000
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
		kv := seqKV{records: map[string][]byte{}}
		if tc.stored != "" {
			kv.records[deviceSeqKey] = []byte(tc.stored)
		}
		got, err := v2api.NextDeviceListSeq(kv, deviceSeqKey, time.Unix(tc.now, 0))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != tc.want {
			t.Errorf("%s: seq %d, want %d", name, got, tc.want)
		}
		if kept := string(kv.records[deviceSeqKey]); kept != strconv.FormatUint(got, 10) {
			t.Errorf("%s: kept %q after %d", name, kept, got)
		}
	}
}
