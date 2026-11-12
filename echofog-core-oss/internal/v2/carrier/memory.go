package carrier

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// DefaultMemoryTTL is how long the working suite is remembered per network and address. It
// matches the v1 fallback-transport memory (30 minutes), so a censored network does not bias
// dials after the device moves back to an open one.
const DefaultMemoryTTL = 30 * time.Minute

const memoryPrefix = "v2/carrier/working/"

// KV is the small persistent key-value view the carrier memory needs. T4.3 adapts the node
// store to it; the carrier package does not depend on the store.
type KV interface {
	// Get returns the value for key and ok=false when the key is absent.
	Get(ctx context.Context, key []byte) (value []byte, ok bool, err error)
	// Put stores value under key.
	Put(ctx context.Context, key, value []byte) error
}

// MemoryConfig configures Memory.
type MemoryConfig struct {
	// KV is the persistent store (T4.3).
	KV KV
	// LocalAddrs returns the device's current non-loopback addresses. On mobile it is the
	// local_addrs callback; net.Interfaces must not be called on the dial path.
	LocalAddrs func() []netip.Addr
	// Now is the injectable clock; nil means time.Now.
	Now func() time.Time
	// TTL is the entry lifetime; zero means DefaultMemoryTTL.
	TTL time.Duration
}

// Memory remembers the suite that last worked for a (network fingerprint, address) pair
// (wire.md §1 rule 5). It is best effort: a missing store, an empty fingerprint or a KV error
// never prevents a dial.
//
// Every record carries the generation it was written in. Forget starts a new generation, so the
// records of the uplink that was left are not read any more, while the network the device is on now
// writes and reads its own records at once (SURV-2, NetworkChanged: the callback reports the new
// addresses before Forget runs, so muting "the current fingerprint" would mute the new network).
type Memory struct {
	kv    KV
	addrs func() []netip.Addr
	now   func() time.Time
	ttl   time.Duration

	mu    sync.Mutex
	epoch uint64
}

// memoryValueLen is the current record: timestamp (8), suite (4), generation (8). A 12-byte record
// written by an older build has generation zero.
const (
	memoryValueLen  = 20
	memoryLegacyLen = 12
	memoryTimeLen   = 8
	memorySuiteAt   = 8
	memorySuiteLen  = 4
	memoryEpochAt   = 12
)

// NewMemory builds the carrier memory. A nil KV makes it a no-op memory.
func NewMemory(cfg MemoryConfig) *Memory {
	m := &Memory{kv: cfg.KV, addrs: cfg.LocalAddrs, now: cfg.Now, ttl: cfg.TTL}
	if m.now == nil {
		m.now = time.Now
	}
	if m.ttl <= 0 {
		m.ttl = DefaultMemoryTTL
	}
	return m
}

// Lookup returns the suite remembered for addr on the current network.
func (m *Memory) Lookup(ctx context.Context, addr string) (uint32, bool, error) {
	key, ok := m.key(addr)
	if !ok {
		return 0, false, nil
	}
	value, found, err := m.kv.Get(ctx, key)
	if err != nil {
		return 0, false, err
	}
	if !found {
		return 0, false, nil
	}
	suite, at, epoch, ok := decodeMemoryValue(value)
	if !ok || epoch != m.generation() || m.now().Sub(at) > m.ttl {
		// A record of the previous network or an expired one is dead weight: drop it instead of
		// keeping the whole history per (fingerprint, address) forever (SURV-2, L1).
		m.drop(ctx, key)
		return 0, false, nil
	}
	return suite, true, nil
}

// decodeMemoryValue reads a record. A legacy 12-byte record belongs to generation zero.
func decodeMemoryValue(value []byte) (suite uint32, at time.Time, epoch uint64, ok bool) {
	switch len(value) {
	case memoryValueLen:
		epoch = binary.BigEndian.Uint64(value[memoryEpochAt:])
	case memoryLegacyLen:
	default:
		return 0, time.Time{}, 0, false
	}
	at = time.Unix(0, int64(binary.BigEndian.Uint64(value[:memoryTimeLen])))
	suite = binary.BigEndian.Uint32(value[memorySuiteAt : memorySuiteAt+memorySuiteLen])
	return suite, at, epoch, true
}

// Remember records that suite worked for addr on the current network.
func (m *Memory) Remember(ctx context.Context, addr string, suite uint32) error {
	key, ok := m.key(addr)
	if !ok {
		return nil
	}
	value := make([]byte, memoryValueLen)
	binary.BigEndian.PutUint64(value[:memoryTimeLen], uint64(m.now().UnixNano()))
	binary.BigEndian.PutUint32(value[memorySuiteAt:memorySuiteAt+memorySuiteLen], suite)
	binary.BigEndian.PutUint64(value[memoryEpochAt:], m.generation())
	return m.kv.Put(ctx, key, value)
}

// key builds the storage key for the current network fingerprint and addr.
func (m *Memory) key(addr string) ([]byte, bool) {
	if m == nil || m.kv == nil || addr == "" || m.addrs == nil {
		return nil, false
	}
	fp := networkFingerprint(m.addrs())
	if fp == "" {
		return nil, false
	}
	sum := sha256.Sum256([]byte(addr))
	return []byte(memoryPrefix + fp + "/" + hex.EncodeToString(sum[:16])), true
}

// generation is the current write generation of the memory.
func (m *Memory) generation() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.epoch
}

// Forget drops what the memory learned on the network that was left: a network change must not
// carry over the preference of the old uplink, even when the local addresses look the same. It
// starts a new generation instead of remembering the current fingerprint, which the platform may
// already report as the new network (SURV-2, H1).
func (m *Memory) Forget() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.epoch++
	m.mu.Unlock()
}

// memoryDeleter is the optional part of KV that lets the memory remove a dead record.
type memoryDeleter interface {
	Delete(ctx context.Context, key []byte) error
}

// drop removes a dead record, best effort: a store without Delete or a failed delete only leaves
// the record for the TTL check to reject again.
func (m *Memory) drop(ctx context.Context, key []byte) {
	if d, ok := m.kv.(memoryDeleter); ok {
		_ = d.Delete(ctx, key)
	}
}

// prefer moves the attempt of the remembered suite to the front, if one exists. KV errors are
// ignored: memory is an optimisation, not a requirement.
func (m *Memory) prefer(ctx context.Context, atts []Attempt) []Attempt {
	if m == nil || m.kv == nil {
		return atts
	}
	for _, a := range atts {
		if a.Addr == nil {
			continue
		}
		suite, ok, err := m.Lookup(ctx, AddressKey(a.Addr))
		if err != nil || !ok {
			continue
		}
		for i, b := range atts {
			if b.Suite != suite {
				continue
			}
			if i == 0 {
				return atts
			}
			out := make([]Attempt, 0, len(atts))
			out = append(out, b)
			out = append(out, atts[:i]...)
			out = append(out, atts[i+1:]...)
			return out
		}
	}
	return atts
}

// networkFingerprint hashes the sorted set of usable local addresses. An empty result means the
// network is not fingerprinted yet and nothing may be remembered.
func networkFingerprint(addrs []netip.Addr) string {
	parts := make([]string, 0, len(addrs))
	seen := make(map[netip.Addr]struct{}, len(addrs))
	for _, a := range addrs {
		if !a.IsValid() || a.IsLoopback() || a.IsUnspecified() {
			continue
		}
		a = a.Unmap()
		if _, ok := seen[a]; ok {
			continue
		}
		seen[a] = struct{}{}
		parts = append(parts, a.String())
	}
	if len(parts) == 0 {
		return ""
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, ",")))
	return hex.EncodeToString(sum[:16])
}

// AddressKey is the address part of the memory key: host:port for direct addresses and the URL
// host with the HTTPS default port for ws2. DNS names are lowercased. An unusable address gives
// an empty key and is never remembered.
func AddressKey(a *pb.Addr) string {
	if a == nil {
		return ""
	}
	if a.GetSuite() == objects.SuiteWS2 {
		u, err := url.Parse(a.GetUrl())
		if err != nil {
			return ""
		}
		host := strings.ToLower(u.Hostname())
		if host == "" {
			return ""
		}
		port := u.Port()
		if port == "" {
			port = "443"
		}
		return net.JoinHostPort(host, port)
	}
	host := strings.ToLower(a.GetHost())
	if host == "" {
		return ""
	}
	return net.JoinHostPort(host, strconv.Itoa(int(a.GetPort())))
}
