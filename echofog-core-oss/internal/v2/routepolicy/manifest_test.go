package routepolicy_test

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
)

var mNow = time.Unix(1_800_000_000, 0)

func mClock() time.Time { return mNow }

func mBody(seq uint64, validIn time.Duration, extra string) []byte {
	return []byte(fmt.Sprintf(`{"seq":%d,"version":"v%d","valid_until":%d,"allowed_cidrs":["198.51.100.0/24"]%s}`,
		seq, seq, mNow.Add(validIn).Unix(), extra))
}

func TestParseManifestAccepts(t *testing.T) {
	pub, priv := keys(t)
	r, err := rp.ParseManifest(rp.Sign(priv, mBody(7, 24*time.Hour, "")), pub, 3, mClock)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if r.Seq != 7 || !r.EntryAllowed("RU", rp.NetMobile, netip.MustParseAddr("198.51.100.5")) {
		t.Fatal("the rules are not the file's")
	}
	// an equal seq is a reload
	if _, err := rp.ParseManifest(rp.Sign(priv, mBody(7, time.Hour, "")), pub, 7, mClock); err != nil {
		t.Fatalf("equal seq: %v", err)
	}
}

func TestParseManifestRefusals(t *testing.T) {
	pub, priv := keys(t)
	otherPub, otherPriv := keys(t)
	big := mBody(9, time.Hour, `,"version_note":"`+strings.Repeat("x", rp.MaxManifestRules)+`"`)
	cases := map[string]struct {
		data []byte
		pub  []byte
		min  uint64
	}{
		"wrong key":      {rp.Sign(otherPriv, mBody(7, time.Hour, "")), pub, 0},
		"no key":         {rp.Sign(priv, mBody(7, time.Hour, "")), nil, 0},
		"unsigned":       {mBody(7, time.Hour, ""), pub, 0},
		"rollback":       {rp.Sign(priv, mBody(6, time.Hour, "")), pub, 7},
		"expired":        {rp.Sign(priv, mBody(7, -time.Second, "")), pub, 0},
		"no valid_until": {rp.Sign(priv, []byte(`{"seq":7}`)), pub, 0},
		"too far ahead":  {rp.Sign(priv, mBody(7, 90*24*time.Hour, "")), pub, 0},
		"oversized":      {rp.Sign(priv, big), pub, 0},
		"truncated":      {rp.Sign(priv, mBody(7, time.Hour, ""))[:70], pub, 0},
	}
	_ = otherPub
	for name, c := range cases {
		if _, err := rp.ParseManifest(c.data, c.pub, c.min, mClock); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// FuzzParseManifest: whatever arrives in a manifest, the intake neither panics nor accepts a file that
// is not signed by the key.
func FuzzParseManifest(f *testing.F) {
	pub, priv := keys(f)
	f.Add(rp.Sign(priv, mBody(7, time.Hour, "")))
	f.Add(rp.Sign(priv, []byte(`{"seq":1,"valid_until":1800000100,"allowed_cidrs":["0.0.0.0/0"],"neighbors":{"RU":["KZ"]}}`)))
	f.Add([]byte{})
	f.Add(make([]byte, 64))
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := rp.ParseManifest(data, pub, 0, mClock)
		if err != nil {
			return
		}
		if len(data) > rp.MaxManifestRules {
			t.Fatalf("accepted %d bytes", len(data))
		}
		if r.Expired() {
			t.Fatal("accepted an expired file")
		}
	})
}
