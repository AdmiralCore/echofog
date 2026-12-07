package chatcrypto

import (
	"crypto/mlkem"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

const sealKeysKey = "v2-seal-kem" // the sealing KEM keys of the device, the current one last

// sealKey is one ML-KEM-768 key sealed envelopes are opened with, kept as its seed. The store
// encrypts what it keeps.
type sealKey struct {
	Seed    []byte `json:"seed"`
	Made    int64  `json:"made"`
	Retired int64  `json:"retired,omitempty"` // when the next one took its place; 0: the current one
}

// sealKeys returns the keys that open envelopes now, the current one last: it makes the first, takes
// a new one when the current is SealKEMRotation old and drops those retired SealKEMKept ago. When a
// change cannot be written the keys kept so far come back with the error: they still open, and the
// new one, which a restart would lose, is not used. The caller holds c.mu.
func (c *Crypto) sealKeys(now time.Time) ([]sealKey, error) {
	var all []sealKey
	raw, err := c.keysKV.Get([]byte(sealKeysKey))
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &all); err != nil {
			return nil, err
		}
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	kept := all[:0]
	for _, k := range all {
		if k.Retired == 0 || now.Sub(time.Unix(k.Retired, 0)) < SealKEMKept {
			kept = append(kept, k)
		}
	}
	changed := len(kept) != len(all)
	n := len(kept)
	if n == 0 || kept[n-1].Retired != 0 || now.Sub(time.Unix(kept[n-1].Made, 0)) >= SealKEMRotation {
		if n > 0 && kept[n-1].Retired == 0 {
			kept[n-1].Retired = now.Unix()
		}
		seed := make([]byte, mlkem.SeedSize)
		if _, err := io.ReadFull(rand.Reader, seed); err != nil {
			return kept[:n], err
		}
		kept, changed = append(kept, sealKey{Seed: seed, Made: now.Unix()}), true
	}
	if changed {
		raw, err := json.Marshal(kept)
		if err != nil {
			return kept[:n], err
		}
		if err := c.keysKV.Put([]byte(sealKeysKey), raw); err != nil {
			return kept[:n], err
		}
	}
	return kept, nil
}

// sealPublic is the encapsulation key the prekeys/2 of now publishes. The caller holds c.mu.
func (c *Crypto) sealPublic(now time.Time) ([]byte, error) {
	all, err := c.sealKeys(now)
	if err != nil {
		return nil, err
	}
	dk, err := mlkem.NewDecapsulationKey768(all[len(all)-1].Seed)
	if err != nil {
		return nil, err
	}
	return dk.EncapsulationKey().Bytes(), nil
}

// sealOpeners are the keys an envelope is tried with, the current one first; with an error, those
// that could still be had. The caller holds c.mu.
func (c *Crypto) sealOpeners(now time.Time) ([]*mlkem.DecapsulationKey768, error) {
	all, kept := c.sealKeys(now)
	out := make([]*mlkem.DecapsulationKey768, 0, len(all))
	for i := len(all) - 1; i >= 0; i-- {
		dk, err := mlkem.NewDecapsulationKey768(all[i].Seed)
		if err != nil {
			return nil, err
		}
		out = append(out, dk)
	}
	return out, kept
}
