package mailbox

import (
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"time"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// ---- internals ------------------------------------------------------------------------------

const authKeyDeriveLabel = "echofog/mailbox2/queue-auth"

// authKeyCipherKey binds the sealed auth key to its queue and to this profile's salt.
func (s *Server) authKeyCipherKey(queue []byte) ([]byte, error) {
	info := make([]byte, 0, len(authKeyDeriveLabel)+len(queue))
	info = append(info, authKeyDeriveLabel...)
	info = append(info, queue...)
	key, err := hkdf.Key(sha256.New, s.salt[:], nil, string(info), chacha20poly1305.KeySize)
	if err != nil {
		return nil, fmt.Errorf("mailbox: auth key KDF: %w", err)
	}
	return key, nil
}

// sealAuthKey replaces the raw key with its SHA-256 id and a sealed copy under the profile salt.
// The store already encrypts values; this keeps the queue record itself from carrying the key
// bytes that decisions.md T7.3 fix 7 says not to store.
func (s *Server) sealAuthKey(queue []byte, rec *queueRecord) error {
	if rec.AuthSealed != ([authKeySealedSize]byte{}) {
		return nil
	}
	raw := rec.legacyAuthKey
	if raw == ([32]byte{}) {
		return ErrCorrupt
	}
	key, err := s.authKeyCipherKey(queue)
	if err != nil {
		return err
	}
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return fmt.Errorf("mailbox: auth key AEAD: %w", err)
	}
	nonce := rec.AuthSealed[:chacha20poly1305.NonceSize]
	if _, err := io.ReadFull(s.rnd, nonce); err != nil {
		return err
	}
	sealed := aead.Seal(nonce, nonce, raw[:], queue)
	if len(sealed) != authKeySealedSize {
		return ErrCorrupt
	}
	rec.AuthKeyID = sha256.Sum256(raw[:])
	return nil
}

func (s *Server) openAuthKey(queue []byte, rec queueRecord) []byte {
	if rec.AuthSealed != ([authKeySealedSize]byte{}) {
		key, err := s.authKeyCipherKey(queue)
		if err != nil {
			return nil
		}
		aead, err := chacha20poly1305.New(key)
		if err != nil {
			return nil
		}
		nonce := rec.AuthSealed[:chacha20poly1305.NonceSize]
		raw, err := aead.Open(nil, nonce, rec.AuthSealed[chacha20poly1305.NonceSize:], queue)
		if err != nil || len(raw) != 32 || sha256.Sum256(raw) != rec.AuthKeyID {
			return nil
		}
		return raw
	}
	if rec.legacyAuthKey != ([32]byte{}) {
		return rec.legacyAuthKey[:]
	}
	return nil
}

// authKeyOf returns the key of a queue, nil when there is none. A read of the store that failed is an
// error: nothing is known of the queue then, and the recipient must not take it for gone.
func (s *Server) authKeyOf(queue []byte) ([]byte, error) {
	raw, err := s.cfg.Store.Get(queueKey(queue))
	// a value that does not open is lost for good, like a record that does not parse
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrValueDamaged) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("mailbox: reading a queue: %w", err)
	}
	rec, err := s.queueFrom(raw)
	if err != nil {
		return nil, nil
	}
	return s.openAuthKey(queue, rec), nil
}

func (s *Server) queueLimits(rec queueRecord) (int, int64) {
	if rec.Public {
		return s.lim.PublicItems, s.lim.PublicBytes
	}
	return s.lim.PrivateItems, s.lim.PrivateBytes
}

func (s *Server) itemExpiry(stored int64) int64 {
	return stored + int64(s.lim.ItemTTL)
}

func (s *Server) loadQueueLocked(q []byte, now time.Time) (queueRecord, error) {
	raw, err := s.cfg.Store.Get(queueKey(q))
	if errors.Is(err, store.ErrNotFound) {
		return queueRecord{}, ErrUnknownQueue
	}
	if err != nil {
		return queueRecord{}, err
	}
	rec, err := s.queueFrom(raw)
	if err != nil {
		return queueRecord{}, err
	}
	if now.Unix() >= rec.Expires {
		if err := s.expireQueueLocked(q, rec, now); err != nil {
			return queueRecord{}, err
		}
		return queueRecord{}, ErrUnknownQueue
	}
	return rec, nil
}

// expireQueueLocked removes an expired queue record and whatever it still holds. Items are
// normally gone by their 7-day life, but a queue created with a shorter ttl must not leave its
// blobs counted against the relay until the slower item expiry catches up.
func (s *Server) expireQueueLocked(q []byte, rec queueRecord, now time.Time) error {
	gone := &removal{queue: q, public: rec.Public}
	err := s.removeAllLocked(rec, gone)
	if err := errors.Join(err, s.countOutLocked(gone, nil, now)); err != nil {
		return err // the queue stays, and the next pass takes it again
	}
	s.drop("record of a removed queue", queueKey(q))
	s.drop("index of a removed queue", queueExpiryKey(q, rec.Expires*int64(time.Second), rec.Public))
	s.drop("owner entry of a removed queue", ownerKey(rec.Owner[:], q))
	return nil
}

// removeAllLocked deletes every counted letter of the queue gone names and notes them there.
func (s *Server) removeAllLocked(rec queueRecord, gone *removal) error {
	q := gone.queue
	prefix := itemPrefix(q)
	var start []byte
	for {
		entries, err := s.page(prefix, start, 64)
		if err != nil {
			return fmt.Errorf("%w: letters of a queue: %w", errNotRead, err)
		}
		if len(entries) == 0 {
			return nil
		}
		for _, e := range entries {
			start = e.Key
			if _, ok := s.writing[string(e.Key)]; ok {
				continue // not counted: its deposit finds the queue gone and takes it back
			}
			id := e.Key[len(prefix):]
			stored, blob, err := parseItemValue(e.Value)
			if e.damaged || err != nil {
				if err := s.dropDamagedLocked(gone, id); err != nil {
					return err
				}
				continue
			}
			if err := s.cfg.Store.Delete(itemKey(q, id)); err != nil {
				return err
			}
			index := expiryKey(q, id, s.itemExpiry(stored), rec.Public)
			if err := s.cfg.Store.Delete(index); err != nil {
				// still counted: the expiry pass takes it out through the entry that stands
				s.log.Warn("mailbox: delete failed", "left", "expiry index of a removed item", "err", err)
				continue
			}
			gone.add(index, int64(len(blob)))
		}
		if len(entries) < 64 {
			return nil
		}
	}
}

// putQueueLocked writes the queue record. Its logical lifetime is the E/ entry written by
// CreateQueue; the store keeps the record one grace period longer as a backstop only.
func (s *Server) putQueueLocked(q []byte, rec queueRecord, now time.Time) error {
	if rec.AuthSealed == ([authKeySealedSize]byte{}) {
		// A v1 record has no queue entry in the index yet; add it while migrating.
		if err := s.cfg.Store.Put(queueExpiryKey(q, rec.Expires*int64(time.Second), rec.Public), expiryIndexValue(0)); err != nil {
			return err
		}
	}
	if err := s.sealAuthKey(q, &rec); err != nil {
		return err
	}
	remaining := time.Unix(rec.Expires, 0).Sub(now) + storeGrace
	if remaining < storeGrace {
		// A queue past its lifetime whose entry the index has not reached yet (a pass that
		// settles item shares first): keep the record until that entry removes it.
		remaining = storeGrace
	}
	return s.cfg.Store.PutTTL(queueKey(q), rec.encode(), remaining)
}

// itemsLocked returns one page and reaps expired records left by an older layout. Live expiry is
// handled by pruneExpiredLocked. The caller holds s.mu.
func (s *Server) itemsLocked(q []byte, rec queueRecord, after []byte, limit int, now time.Time) ([]Item, bool, error) {
	var used int
	return s.pageLocked(q, rec, after, limit, now, &used)
}

// pageLocked is itemsLocked for a page that several queues share: used is what the page holds already.
func (s *Server) pageLocked(q []byte, rec queueRecord, after []byte, limit int, now time.Time, used *int) ([]Item, bool, error) {
	if limit <= 0 {
		return nil, false, nil
	}
	prefix := itemPrefix(q)
	start := []byte(nil)
	if len(after) > 0 {
		start = itemKey(q, after)
	}

	items := make([]Item, 0, min(limit, fetchScanChunk))
	gone := &removal{queue: q, public: rec.Public}
	more := false
	live := 0
	want := limit + 1

scan:
	for {
		n := want - live
		if n > fetchScanChunk {
			n = fetchScanChunk
		}
		if n <= 0 {
			break
		}
		entries, err := s.page(prefix, start, n)
		if err != nil {
			return nil, false, err
		}
		if len(entries) == 0 {
			break
		}
		for _, e := range entries {
			start = e.Key
			if _, ok := s.writing[string(e.Key)]; ok {
				continue
			}
			id := e.Key[len(prefix):]
			stored, blob, ok, err := s.liveLetterLocked(gone, id, e, now)
			if err != nil {
				return nil, false, errors.Join(err, s.countOutLocked(gone, &rec, now))
			}
			if !ok {
				continue
			}
			if live >= limit {
				more = true
				break scan
			}
			// Keep the encoded ITEMS message under its normative maximum (services.md §5.1).
			// The per-item overhead of the protobuf encoding is well under 64 bytes.
			if *used > 0 && *used+len(blob)+maxItemOverhead > MaxItemsBytes {
				more = true
				break scan
			}
			*used += len(blob) + maxItemOverhead
			items = append(items, Item{
				ID:     append([]byte(nil), id...),
				Blob:   append([]byte(nil), blob...),
				Stored: uint64(time.Unix(0, stored).Unix()),
			})
			live++
		}
		if len(entries) < n {
			break
		}
	}
	if err := s.countOutLocked(gone, &rec, now); err != nil {
		return nil, false, err
	}
	var given uint64
	for _, it := range items {
		given += uint64(len(it.Blob))
	}
	s.trafficAddLocked(now, given)
	return items, more, nil
}
