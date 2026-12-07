package keymanager

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"sort"
	"time"

	"github.com/awnumar/memguard"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
)

// Secret keys that live in the database (prekeys, ratchet sessions) are sealed with a key derived
// from the account, so a copied profile folder does not reveal them without the identity, which is
// itself stored encrypted with the app password.

const (
	StorageKeyIndex = 4
	// SignedPreKeyRetention keeps a replaced signed prekey long enough for every bundle that names
	// it to expire (bundles are valid for 30 days).
	SignedPreKeyRetention = 35 * 24 * time.Hour
	// OPKRetention: a one-time prekey nobody used in this time was in a bundle that expired.
	OPKRetention = 35 * 24 * time.Hour
	// JITOPKRetention: a one-time prekey handed to a peer that asked for our bundle directly is
	// used at once by a peer that means to start a session; one unused this long never will be.
	JITOPKRetention = 72 * time.Hour
	// MaxJITOPKs is the most one-time prekeys handed out on request kept at once. Past it the
	// oldest go, so a peer asking over and over, under ever new IDs, cannot fill the disk. The
	// prekeys of published bundles are kept apart and never evicted for these.
	MaxJITOPKs = 2048

	// JITMinAge: a handed-out one-time prekey younger than this is never evicted to make room; a peer that
	// asked for it is about to use it. When only such prekeys fill the table, no more are handed out.
	JITMinAge = time.Hour

	// JITHeldFor: a handed-out prekey evicted to make room is kept this much longer, only to open an init that
	// names it (one that lay in a mailbox); it is never handed out again.
	JITHeldFor    = 24 * time.Hour
	jitHeldPrefix = "jheld:"

	spkCurrentKey = "spk:current"
	spkOldPrefix  = "spk:old:"
	opkPrefix     = "opk:"
	jitOPKPrefix  = "jopk:"
)

var ErrSealedOpen = errors.New("sealed value cannot be opened")

// StorageKey is the key that seals secrets in the database.
func (am *AccountManager) StorageKey() (*memguard.Enclave, error) {
	am.mu.Lock()
	defer am.mu.Unlock()
	if am.storageKey != nil {
		return am.storageKey, nil
	}
	seedEnc, _, err := deriveSecureSLIP0010(am.AccountKey, am.AccountCC, HardenedIndexStandard+StorageKeyIndex)
	if err != nil {
		return nil, err
	}
	seed, err := seedEnc.Open()
	if err != nil {
		return nil, err
	}
	defer seed.Destroy()
	key := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, seed.Bytes(), nil, []byte(am.options.storageKeyInfo())), key); err != nil {
		return nil, err
	}
	am.storageKey = memguard.NewEnclave(key) // wipes key
	return am.storageKey, nil
}

// SealValue encrypts a secret for the database; name is the database key, so a sealed value cannot
// be moved under another name.
func SealValue(keyEnc *memguard.Enclave, name, plain []byte) ([]byte, error) {
	key, err := keyEnc.Open()
	if err != nil {
		return nil, err
	}
	defer key.Destroy()
	aead, err := chacha20poly1305.NewX(key.Bytes())
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(plain)+aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, name), nil
}

// OpenValue reverses SealValue.
func OpenValue(keyEnc *memguard.Enclave, name, sealed []byte) ([]byte, error) {
	key, err := keyEnc.Open()
	if err != nil {
		return nil, err
	}
	defer key.Destroy()
	aead, err := chacha20poly1305.NewX(key.Bytes())
	if err != nil {
		return nil, err
	}
	if len(sealed) < aead.NonceSize()+aead.Overhead() {
		return nil, ErrSealedOpen
	}
	out, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], name)
	if err != nil {
		return nil, ErrSealedOpen
	}
	return out, nil
}

func (am *AccountManager) seal(name, plain []byte) ([]byte, error) {
	k, err := am.StorageKey()
	if err != nil {
		return nil, err
	}
	return SealValue(k, name, plain)
}

// open reads a sealed value; values written before sealing existed have exactly legacyLen bytes.
func (am *AccountManager) open(name, data []byte, legacyLen int) ([]byte, error) {
	if len(data) == legacyLen {
		return append([]byte(nil), data...), nil
	}
	k, err := am.StorageKey()
	if err != nil {
		return nil, err
	}
	return OpenValue(k, name, data)
}

// timedSecret is created-at (8 bytes, unix seconds) followed by a 32-byte private key.
func timedSecret(created time.Time, priv []byte) []byte {
	out := make([]byte, 40)
	binary.BigEndian.PutUint64(out[:8], uint64(created.Unix()))
	copy(out[8:], priv)
	return out
}

func (am *AccountManager) storeOPK(pub [32]byte, priv []byte) error {
	return am.storeOPKAt(opkPrefix, pub, priv)
}

func (am *AccountManager) storeOPKAt(prefix string, pub [32]byte, priv []byte) error {
	name := append([]byte(prefix), pub[:]...)
	plain := timedSecret(time.Now(), priv)
	defer memguard.WipeBytes(plain)
	sealed, err := am.seal(name, plain)
	if err != nil {
		return err
	}
	return am.storage.Set(name, sealed)
}

// OpenOPK returns the private half of one of our one-time prekeys without using it up.
func (am *AccountManager) OpenOPK(pub [32]byte) (*memguard.Enclave, error) {
	name := append([]byte(opkPrefix), pub[:]...)
	data, err := am.storage.Get(name)
	if err != nil {
		name = append([]byte(jitOPKPrefix), pub[:]...)
		if data, err = am.storage.Get(name); err != nil {
			if data, name, err = am.heldOPK(pub); err != nil {
				return nil, ErrOPKNotFound
			}
		}
	}
	plain, err := am.open(name, data, 32)
	memguard.WipeBytes(data)
	if err != nil {
		return nil, err
	}
	defer memguard.WipeBytes(plain)
	if len(plain) == 40 {
		return memguard.NewEnclave(append([]byte(nil), plain[8:]...)), nil
	}
	if len(plain) == 32 {
		return memguard.NewEnclave(append([]byte(nil), plain...)), nil
	}
	return nil, ErrOPKNotFound
}

// heldOPK is the sealed record of an evicted prekey that is still held, with its name; one held past JITHeldFor is
// wiped from the store.
func (am *AccountManager) heldOPK(pub [32]byte) (data, name []byte, err error) {
	name = append([]byte(jitHeldPrefix), pub[:]...)
	if data, err = am.storage.Get(name); err != nil {
		return nil, nil, err
	}
	plain, err := am.open(name, data, -1)
	if err != nil || len(plain) != 40 {
		memguard.WipeBytes(plain)
		return nil, nil, ErrOPKNotFound
	}
	evicted := time.Unix(int64(binary.BigEndian.Uint64(plain[:8])), 0)
	memguard.WipeBytes(plain)
	if time.Since(evicted) > JITHeldFor {
		_ = am.storage.Delete(name)
		return nil, nil, ErrOPKNotFound
	}
	return data, name, nil
}

// holdOPK moves a handed-out prekey that is evicted to the held ones, dated now.
func (am *AccountManager) holdOPK(key []byte, now time.Time) {
	defer func() { _ = am.storage.Delete(key) }()
	data, err := am.storage.Get(key)
	if err != nil {
		return
	}
	plain, err := am.open(key, data, -1)
	defer memguard.WipeBytes(plain)
	if err != nil || len(plain) != 40 {
		return // nothing readable to hold
	}
	name := append([]byte(jitHeldPrefix), key[len(jitOPKPrefix):]...)
	held := timedSecret(now, plain[8:])
	defer memguard.WipeBytes(held)
	sealed, err := am.seal(name, held)
	if err == nil {
		err = am.storage.Set(name, sealed)
	}
	if err != nil {
		slog.Warn("failed to hold an evicted prekey", "err", err)
	}
}

// trimHeldLocked wipes the held prekeys past JITHeldFor and, past MaxJITOPKs of them, the oldest. Caller holds am.opkMu.
func (am *AccountManager) trimHeldLocked(now time.Time) {
	entries, err := am.storage.FindValues([]byte(jitHeldPrefix), 0)
	if err != nil {
		return
	}
	type aged struct {
		key []byte
		at  time.Time
	}
	kept := make([]aged, 0, len(entries))
	for _, e := range entries {
		plain, err := am.open(e.Key, e.Value, -1)
		var at time.Time
		if err == nil && len(plain) == 40 {
			at = time.Unix(int64(binary.BigEndian.Uint64(plain[:8])), 0)
		}
		memguard.WipeBytes(plain)
		if now.Sub(at) > JITHeldFor {
			_ = am.storage.Delete(e.Key)
			continue
		}
		kept = append(kept, aged{e.Key, at})
	}
	if len(kept) > MaxJITOPKs {
		sort.Slice(kept, func(i, j int) bool { return kept[i].at.Before(kept[j].at) })
		for _, k := range kept[:len(kept)-MaxJITOPKs] {
			_ = am.storage.Delete(k.key)
		}
	}
}

// DeleteOPK uses up a one-time prekey: a second session with it is impossible.
func (am *AccountManager) DeleteOPK(pub [32]byte) error {
	// A sweep moves a handed-out key to the held ones under this lock: look and erase under it too,
	// or a key used up during the move stays among the held.
	am.opkMu.Lock()
	defer am.opkMu.Unlock()
	handedOut := false
	if jit := append([]byte(jitOPKPrefix), pub[:]...); am.storage.Exists(jit) {
		if err := am.storage.Delete(jit); err != nil {
			return err
		}
		if am.jitCount > 0 {
			am.jitCount--
		}
		handedOut = true
	}
	if held := append([]byte(jitHeldPrefix), pub[:]...); am.storage.Exists(held) {
		if err := am.storage.Delete(held); err != nil {
			return err
		}
		handedOut = true
	}
	if handedOut {
		return nil
	}
	return am.storage.Delete(append([]byte(opkPrefix), pub[:]...))
}

// jitSweepGap is the least time between two sweeps that a request for a prekey starts.
const jitSweepGap = 5 * time.Second

// ErrJITExhausted: MaxJITOPKs handed-out prekeys are stored and none may be evicted yet.
var ErrJITExhausted = errors.New("keymanager: handed-out one-time prekeys exhausted")

// newJITOPK makes and stores a one-time prekey for a bundle handed out on request, making room
// first when MaxJITOPKs are stored.
func (am *AccountManager) newJITOPK() ([32]byte, error) {
	am.opkMu.Lock()
	defer am.opkMu.Unlock()
	now := time.Now()
	if !am.jitCounted || (am.jitCount*4 >= MaxJITOPKs*3 && now.Sub(am.jitSweptAt) >= jitSweepGap) {
		// less than a quarter of the room is left: it is made in good time (and a table that is full is
		// looked at again no oftener than jitSweepGap, so asking over and over does not cost a scan each time)
		am.sweepJITLocked(now)
		am.jitSweptAt = now
	}
	if am.jitCount >= MaxJITOPKs {
		if now.Sub(am.jitExhaustedAt) >= time.Minute {
			am.jitExhaustedAt = now
			slog.Info("delivery: prekeys exhausted", "stored", am.jitCount, "max", MaxJITOPKs)
		}
		return [32]byte{}, ErrJITExhausted
	}
	pub, privEnc, err := GenerateSingleOPK()
	if err != nil {
		return pub, err
	}
	locked, err := privEnc.Open()
	if err != nil {
		return pub, ErrEnclaveOpenFailed
	}
	err = am.storeOPKAt(jitOPKPrefix, pub, locked.Bytes())
	locked.Destroy()
	if err != nil {
		return pub, ErrSaveOPKFailed
	}
	am.jitCount++
	return pub, nil
}

// StoredJITOPKs is how many one-time prekeys handed out on request are stored and unused.
func (am *AccountManager) StoredJITOPKs() int {
	am.opkMu.Lock()
	defer am.opkMu.Unlock()
	if !am.jitCounted {
		am.sweepJITLocked(time.Now())
	}
	return am.jitCount
}

// SweepJITOPKs deletes the one-time prekeys handed out on request more than JITOPKRetention ago,
// and returns how many are left.
func (am *AccountManager) SweepJITOPKs() int {
	am.opkMu.Lock()
	defer am.opkMu.Unlock()
	am.sweepJITLocked(time.Now())
	return am.jitCount
}

// sweepJITLocked deletes the handed-out prekeys past JITOPKRetention and, when MaxJITOPKs are
// still stored, the oldest down to three quarters of it, then counts what is left. Caller holds
// am.opkMu.
func (am *AccountManager) sweepJITLocked(now time.Time) {
	entries, err := am.storage.FindValues([]byte(jitOPKPrefix), 0)
	if err != nil {
		return
	}
	type aged struct {
		key     []byte
		created time.Time
	}
	kept := make([]aged, 0, len(entries))
	for _, e := range entries {
		plain, err := am.open(e.Key, e.Value, -1)
		if err != nil || len(plain) != 40 {
			memguard.WipeBytes(plain)
			kept = append(kept, aged{e.Key, time.Time{}}) // undated: first to go when full
			continue
		}
		created := time.Unix(int64(binary.BigEndian.Uint64(plain[:8])), 0)
		memguard.WipeBytes(plain)
		if now.Sub(created) > JITOPKRetention {
			_ = am.storage.Delete(e.Key)
			continue
		}
		kept = append(kept, aged{e.Key, created})
	}
	if len(kept)*4 >= MaxJITOPKs*3 {
		// down to half the table, oldest first, and only what nobody asked for within JITMinAge: a prekey
		// handed to an honest peer a moment ago is not given up to make room for a flood
		sort.Slice(kept, func(i, j int) bool { return kept[i].created.Before(kept[j].created) })
		drop := 0
		for drop < len(kept)-MaxJITOPKs/2 && now.Sub(kept[drop].created) >= JITMinAge {
			am.holdOPK(kept[drop].key, now)
			drop++
		}
		kept = kept[drop:]
		if drop > 0 {
			am.trimHeldLocked(now)
		}
	}
	am.jitCount, am.jitCounted = len(kept), true
}

// purgeOld drops one-time prekeys and replaced signed prekeys that no valid bundle names any more.
// It runs at most once an hour.
func (am *AccountManager) purgeOld() {
	am.mu.Lock()
	if time.Since(am.lastPurge) < time.Hour {
		am.mu.Unlock()
		return
	}
	am.lastPurge = time.Now()
	am.mu.Unlock()

	for _, p := range []struct {
		prefix string
		keep   time.Duration
		legacy int
	}{{opkPrefix, OPKRetention, 32}, {jitOPKPrefix, JITOPKRetention, -1}, {jitHeldPrefix, JITHeldFor, -1}, {spkOldPrefix, SignedPreKeyRetention, 40}} {
		entries, err := am.storage.FindValues([]byte(p.prefix), 0)
		if err != nil {
			continue
		}
		for _, e := range entries {
			plain, err := am.open(e.Key, e.Value, p.legacy)
			if err != nil || len(plain) != 40 {
				memguard.WipeBytes(plain)
				continue // legacy one-time prekeys carry no date; they go when used
			}
			created := time.Unix(int64(binary.BigEndian.Uint64(plain[:8])), 0)
			memguard.WipeBytes(plain)
			if time.Since(created) > p.keep {
				if err := am.storage.Delete(e.Key); err != nil {
					slog.Warn("failed to delete an expired prekey", "err", err)
				}
			}
		}
	}
	am.purgeOldKEM()
	am.opkMu.Lock()
	am.jitCounted = false // count the handed-out prekeys again
	am.opkMu.Unlock()
}
