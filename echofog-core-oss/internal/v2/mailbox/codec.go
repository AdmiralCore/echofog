package mailbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// ---- storage layout -------------------------------------------------------------------------

// Queue records are versioned; the version is the first byte. Version 2 keeps a hash of the
// queue's auth key and the key itself sealed under the profile salt, never the raw key bytes.
// Version 3 keeps the owner as an HMAC of its node ID under the salt (Server.owner); versions 1
// and 2 held the node ID itself and are rewritten when the relay starts.
const (
	queueRecordVersion       byte = 3
	queueRecordVersionOpen   byte = 2
	queueRecordVersionLegacy byte = 1
	authKeySealedSize             = chacha20poly1305.NonceSize + 32 + chacha20poly1305.Overhead
)

// queueRecordSize is version(1) + flags(1) + pow_bits(1) + auth_id(32) + auth_sealed(60) +
// created(8) + expires(8) + count(4) + bytes(8) + owner(32).
const queueRecordSize = 1 + 1 + 1 + 32 + authKeySealedSize + 8 + 8 + 4 + 8 + 32

// queueRecordLegacySize is the read-only layout written before the fix round: it carried the
// raw auth_key. Records of this layout are accepted and rewritten as version 2.
const queueRecordLegacySize = 1 + 1 + 1 + 32 + 8 + 8 + 4 + 8 + 32

type queueRecord struct {
	Public    bool
	PowBits   uint32
	AuthKeyID [32]byte
	// AuthSealed is ChaCha20-Poly1305(nonce, key = HKDF(profile salt, queue), aad = queue) over
	// the 32-byte raw auth key. The store sees a verifier and a sealed binding, not the key.
	AuthSealed [authKeySealedSize]byte
	Created    int64
	Expires    int64
	Count      uint32
	Bytes      int64
	Owner      [32]byte
	// Kept: only Owner deposits and acknowledges (the card of a short link).
	Kept bool
	// openOwner: Owner was read from a layout that held the node ID itself.
	openOwner bool

	// legacyAuthKey is filled only when a version 1 record is read; putQueueLocked re-seals it.
	legacyAuthKey [32]byte
}

func (r queueRecord) encode() []byte {
	b := make([]byte, queueRecordSize)
	b[0] = queueRecordVersion
	if r.Public {
		b[1] = 1
	}
	if r.Kept {
		b[1] |= 2
	}
	b[2] = byte(r.PowBits)
	copy(b[3:35], r.AuthKeyID[:])
	copy(b[35:35+authKeySealedSize], r.AuthSealed[:])
	off := 35 + authKeySealedSize
	binary.BigEndian.PutUint64(b[off:off+8], uint64(r.Created))
	binary.BigEndian.PutUint64(b[off+8:off+16], uint64(r.Expires))
	binary.BigEndian.PutUint32(b[off+16:off+20], r.Count)
	binary.BigEndian.PutUint64(b[off+20:off+28], uint64(r.Bytes))
	copy(b[off+28:off+60], r.Owner[:])
	return b
}

func parseQueueRecord(b []byte) (queueRecord, error) {
	var r queueRecord
	switch {
	case len(b) == queueRecordSize && (b[0] == queueRecordVersion || b[0] == queueRecordVersionOpen):
		r.openOwner = b[0] == queueRecordVersionOpen
		r.Public = b[1]&1 != 0
		r.Kept = b[1]&2 != 0
		r.PowBits = uint32(b[2])
		copy(r.AuthKeyID[:], b[3:35])
		copy(r.AuthSealed[:], b[35:35+authKeySealedSize])
		off := 35 + authKeySealedSize
		r.Created = int64(binary.BigEndian.Uint64(b[off : off+8]))
		r.Expires = int64(binary.BigEndian.Uint64(b[off+8 : off+16]))
		r.Count = binary.BigEndian.Uint32(b[off+16 : off+20])
		r.Bytes = int64(binary.BigEndian.Uint64(b[off+20 : off+28]))
		copy(r.Owner[:], b[off+28:off+60])
		return r, nil
	case len(b) == queueRecordLegacySize && b[0] == queueRecordVersionLegacy:
		r.Public = b[1]&1 != 0
		r.PowBits = uint32(b[2])
		copy(r.legacyAuthKey[:], b[3:35])
		r.AuthKeyID = sha256.Sum256(r.legacyAuthKey[:])
		r.Created = int64(binary.BigEndian.Uint64(b[35:43]))
		r.Expires = int64(binary.BigEndian.Uint64(b[43:51]))
		r.Count = binary.BigEndian.Uint32(b[51:55])
		r.Bytes = int64(binary.BigEndian.Uint64(b[55:63]))
		copy(r.Owner[:], b[63:95])
		r.openOwner = true
		return r, nil
	default:
		return r, ErrCorrupt
	}
}

// noAuthKey reports a record that parses and cannot be written back: it has no key to seal.
func (r *queueRecord) noAuthKey() bool {
	return r.AuthSealed == ([authKeySealedSize]byte{}) && r.legacyAuthKey == ([32]byte{})
}

func queueKey(q []byte) []byte {
	out := make([]byte, 0, 2+len(q))
	out = append(out, "q/"...)
	return append(out, q...)
}

func itemPrefix(q []byte) []byte {
	out := make([]byte, 0, 3+len(q))
	out = append(out, "i/"...)
	out = append(out, q...)
	return append(out, '/')
}

func itemKey(q, id []byte) []byte {
	out := itemPrefix(q)
	return append(out, id...)
}

// The expiry index is sorted by expiry time first: one scan from "E/" walks every entry that has
// passed its logical lifetime, so the relay counters never depend on badger's TTL deleting an
// item before someone looks at it (decisions.md T7.3 fix 1).
const expiryIndexPrefix = "E/"

func expiryKey(q, id []byte, expires int64, public bool) []byte {
	b := make([]byte, 0, 2+8+1+len(q)+len(id))
	b = append(b, expiryIndexPrefix...)
	b = binary.BigEndian.AppendUint64(b, uint64(expires))
	if public {
		b = append(b, 1)
	} else {
		b = append(b, 0)
	}
	b = append(b, q...)
	return append(b, id...)
}

// queueExpiryKey is the index entry of a whole queue: flag bit 1, zero item id.
func queueExpiryKey(q []byte, expires int64, public bool) []byte {
	b := expiryKey(q, make([]byte, ItemSize), expires, public)
	b[10] |= 2
	return b
}

func parseExpiryKey(b []byte) (expires int64, public, isQueue bool, q, id []byte, err error) {
	const fixed = 2 + 8 + 1
	if len(b) != fixed+QueueSize+ItemSize || !bytes.HasPrefix(b, []byte(expiryIndexPrefix)) {
		return 0, false, false, nil, nil, ErrCorrupt
	}
	expires = int64(binary.BigEndian.Uint64(b[2:10]))
	public = b[10]&1 != 0
	isQueue = b[10]&2 != 0
	q = b[fixed : fixed+QueueSize]
	id = b[fixed+QueueSize:]
	return expires, public, isQueue, q, id, nil
}

func expiryIndexValue(size int64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(size))
	return b
}

func parseExpiryIndexValue(b []byte) (int64, error) {
	if len(b) != 8 {
		return 0, ErrCorrupt
	}
	return int64(binary.BigEndian.Uint64(b)), nil
}

func dedupeKey(hash []byte) []byte {
	out := make([]byte, 0, 2+len(hash))
	out = append(out, "d/"...)
	return append(out, hash...)
}

// directDedupeHash commits to the queue and to SHA-256(blob), so one proof of work buys one slot
// (services.md 5.2). It is separate from the FORWARD memory, which commits to the sealed bytes.
func directDedupeHash(queue, blob []byte) []byte {
	sum := sha256.Sum256(blob)
	h := sha256.New()
	_, _ = h.Write([]byte("echofog/mailbox2/deposit-dedupe"))
	_, _ = h.Write(queue)
	_, _ = h.Write(sum[:])
	return h.Sum(nil)
}

// directDedupeKey is the memory of a direct DEPOSIT into a public queue.
func directDedupeKey(hash []byte) []byte {
	return append([]byte("p/"), hash...)
}

// dedupeIndexPrefix sorts the direct-deposit memories by expiry, so the oldest are reclaimed from
// the front without scanning the whole keyspace (AD19: the store TTL is only a backstop).
const dedupeIndexPrefix = "P/"

func dedupeIndexKey(expires int64, hash []byte) []byte {
	b := make([]byte, 0, len(dedupeIndexPrefix)+8+len(hash))
	b = append(b, dedupeIndexPrefix...)
	b = binary.BigEndian.AppendUint64(b, uint64(expires))
	return append(b, hash...)
}

func parseDedupeIndexKey(b []byte) (int64, []byte, error) {
	const fixed = len(dedupeIndexPrefix) + 8
	if len(b) != fixed+sha256.Size || !bytes.HasPrefix(b, []byte(dedupeIndexPrefix)) {
		return 0, nil, ErrCorrupt
	}
	return int64(binary.BigEndian.Uint64(b[len(dedupeIndexPrefix):fixed])), b[fixed:], nil
}

// dedupeExpiry is the logical lifetime of a direct-deposit memory: its item's expiry.
func dedupeExpiry(expires int64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(expires))
	return b
}

func ownerPrefix(opaque []byte) []byte {
	out := make([]byte, 0, 2+len(opaque)+1)
	out = append(out, "o/"...)
	out = append(out, opaque...)
	return append(out, '/')
}

func ownerKey(opaque, q []byte) []byte {
	out := ownerPrefix(opaque)
	return append(out, q...)
}

func totalsKey(public bool) []byte {
	if public {
		return []byte("s/public")
	}
	return []byte("s/private")
}

// itemValueVersion marks the nanosecond layout. Version 0 is the old 8-byte Unix-seconds layout;
// its first byte is zero at current dates, so the two are unambiguous.
const itemValueVersion byte = 2

func encodeItem(stored int64, blob []byte) []byte {
	b := make([]byte, 9, 9+len(blob))
	b[0] = itemValueVersion
	binary.BigEndian.PutUint64(b[1:9], uint64(stored))
	return append(b, blob...)
}

// parseItemValue returns the internal stored time in Unix nanoseconds.
func parseItemValue(b []byte) (stored int64, blob []byte, err error) {
	if len(b) >= 9 && b[0] == itemValueVersion {
		return int64(binary.BigEndian.Uint64(b[1:9])), b[9:], nil
	}
	if len(b) >= 8 {
		return int64(binary.BigEndian.Uint64(b[:8])) * int64(time.Second), b[8:], nil
	}
	return 0, nil, ErrCorrupt
}

func itemBlobLen(raw []byte) int64 {
	if len(raw) >= 9 && raw[0] == itemValueVersion {
		return int64(len(raw) - 9)
	}
	if len(raw) > 8 {
		return int64(len(raw) - 8)
	}
	return 0
}

type counter struct {
	Items uint64
	Bytes uint64
}

func encodeCounter(c counter) []byte {
	b := make([]byte, 16)
	binary.BigEndian.PutUint64(b[:8], c.Items)
	binary.BigEndian.PutUint64(b[8:], c.Bytes)
	return b
}

func parseCounter(b []byte) (counter, error) {
	if len(b) != 16 {
		return counter{}, ErrCorrupt
	}
	return counter{
		Items: binary.BigEndian.Uint64(b[:8]),
		Bytes: binary.BigEndian.Uint64(b[8:]),
	}, nil
}
