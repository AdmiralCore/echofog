// Package entrymem keeps the few nodes this node has itself reached through sources it trusts, to
// come back to the network through them when no entry node answers. It keeps addresses, not cards: a
// card lives a week, and a node away for longer still finds the way.
package entrymem

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// Roles and limits.
const (
	RoleEntry   = "entry"
	RoleMailbox = "mailbox"
	RoleRelay   = "relay"
	Max         = 64
	TTL         = 30 * 24 * time.Hour

	// perNode addresses of one node are kept, and a success is written again after noteEvery.
	perNode   = 2
	noteEvery = time.Hour
)

var recordKey = []byte("nodes")

// maxRecord is far above what Max nodes take: a larger record is not read.
const maxRecord = 256 << 10

// KV is what the memory needs of the profile store.
type KV interface {
	Get(key []byte) ([]byte, error)
	Put(key, value []byte) error
}

type node struct {
	Device  []byte   `json:"d"`
	Account []byte   `json:"a,omitempty"`
	Role    string   `json:"r"`
	Lines   []string `json:"l"`
	LastOK  int64    `json:"ok"`
	Fails   int      `json:"f,omitempty"`
}

// Remembered is one node as the window shows it.
type Remembered struct {
	Device [32]byte
	Role   string
	LastOK time.Time
	Fails  int
}

// Line is one address of a remembered node, as a line of an entry list.
type Line struct {
	Device [32]byte
	// Account is the key of the account of the device: the caller leaves out those it must not dial.
	Account [32]byte
	Text    string
}

// Memory is the list. It is safe for concurrent use.
type Memory struct {
	kv    KV
	now   func() time.Time
	mu    sync.Mutex
	nodes []node
	// forgotten in this run: a session that is up does not write them down again
	forgotten map[[32]byte]bool
}

// Open reads the list kept in kv. A list that cannot be read is empty; what is damaged is left out
// and said in the journal, and never stops the start.
func Open(kv KV, now func() time.Time) *Memory {
	m := &Memory{kv: kv, now: now}
	raw, err := kv.Get(recordKey)
	if errors.Is(err, store.ErrNotFound) {
		return m
	}
	var in []node
	switch {
	case err != nil:
	case len(raw) > maxRecord:
		err = errors.New("the record is too large")
	default:
		err = json.Unmarshal(raw, &in)
	}
	if err != nil {
		slog.Warn("entry memory: the remembered nodes cannot be read and are forgotten", "err", err)
		return m
	}
	dropped := 0
	for _, n := range in {
		if len(n.Device) != 32 || len(m.nodes) == Max {
			dropped++
			continue
		}
		n.Lines = n.Lines[:min(len(n.Lines), perNode)]
		m.nodes = append(m.nodes, n)
	}
	if dropped > 0 {
		slog.Warn("entry memory: records that cannot be read are left out", "count", dropped)
	}
	return m
}

// linesOf are the entry lines of the addresses of a card.
func linesOf(c *objects.Card) (out []string) {
	masks := c.MaskKeys()
	for _, a := range c.Addrs() {
		i := int(a.GetMask())
		if i < 1 || i > len(masks) || len(out) == perNode {
			continue
		}
		k, err := keys.ParseKind(masks[i-1].GetKey(), keys.X25519)
		if err != nil {
			continue
		}
		var scheme, sni string
		switch a.GetSuite() {
		case objects.SuiteNoise3:
			scheme = "noise3"
		case objects.SuiteReality2QUIC:
			scheme, sni = "reality2-quic", objects.SuiteParams(a).GetSni()
		case objects.SuiteReality2TCP:
			scheme, sni = "reality2-tcp", objects.SuiteParams(a).GetSni()
		default:
			continue
		}
		// a card may say anything here, and the line is read back as text
		if strings.IndexFunc(a.GetHost()+sni, func(r rune) bool { return r <= ' ' || strings.ContainsRune("&?#/@", r) }) >= 0 {
			continue
		}
		if scheme != "noise3" && sni == "" {
			continue
		}
		line := fmt.Sprintf("%s://%s?mask=%x", scheme, net.JoinHostPort(a.GetHost(), strconv.Itoa(int(a.GetPort()))), k.Key())
		if sni != "" {
			line += "&sni=" + sni
		}
		out = append(out, line+"&device="+hex.EncodeToString(c.DeviceID[:]))
	}
	return out
}

func (m *Memory) find(device [32]byte) int {
	return slices.IndexFunc(m.nodes, func(n node) bool { return [32]byte(n.Device) == device })
}

// order puts the best first: fewer failures, then the later success.
func (m *Memory) order() {
	limit := m.now().Add(-TTL).Unix()
	m.nodes = slices.DeleteFunc(m.nodes, func(n node) bool { return n.LastOK < limit })
	slices.SortStableFunc(m.nodes, func(a, b node) int {
		if a.Fails != b.Fails {
			return a.Fails - b.Fails
		}
		return int(b.LastOK - a.LastOK)
	})
}

func (m *Memory) save() {
	m.order()
	if len(m.nodes) > Max {
		m.nodes = m.nodes[:Max]
	}
	if raw, err := json.Marshal(m.nodes); err == nil {
		_ = m.kv.Put(recordKey, raw) // best effort: the memory of this run stands
	}
}

// Note records that a session with a node of a trusted source is up.
func (m *Memory) Note(c *objects.Card, role string) {
	if c == nil {
		return
	}
	lines := linesOf(c)
	if len(lines) == 0 {
		return
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.forgotten[c.DeviceID] {
		return
	}
	n := node{Device: append([]byte(nil), c.DeviceID[:]...), Account: append([]byte(nil), c.Account.Key()...), Role: role, Lines: lines, LastOK: now.Unix()}
	if i := m.find(c.DeviceID); i >= 0 {
		old := m.nodes[i]
		if old.Role == RoleEntry {
			n.Role = RoleEntry
		}
		if old.Fails == 0 && old.Role == n.Role && slices.Equal(old.Lines, lines) && now.Unix()-old.LastOK < int64(noteEvery/time.Second) {
			return
		}
		m.nodes[i] = n
	} else {
		m.nodes = append(m.nodes, n)
	}
	m.save()
}

// Failed records a dial that brought nothing.
func (m *Memory) Failed(device [32]byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := m.find(device); i >= 0 {
		m.nodes[i].Fails++
		m.save()
	}
}

// Forget removes a node; it is not noted again before a restart.
func (m *Memory) Forget(device [32]byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.forgotten == nil {
		m.forgotten = map[[32]byte]bool{}
	}
	m.forgotten[device] = true
	if i := m.find(device); i >= 0 {
		m.nodes = slices.Delete(m.nodes, i, i+1)
		m.save()
	}
}

// List is what is kept, best first.
func (m *Memory) List() (out []Remembered) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.order()
	for _, n := range m.nodes {
		out = append(out, Remembered{Device: [32]byte(n.Device), Role: n.Role, LastOK: time.Unix(n.LastOK, 0), Fails: n.Fails})
	}
	return out
}

// Lines are the addresses that can be dialed, best node first.
func (m *Memory) Lines() (out []Line) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.order()
	for _, n := range m.nodes {
		var account [32]byte
		copy(account[:], n.Account)
		for _, l := range n.Lines {
			out = append(out, Line{Device: [32]byte(n.Device), Account: account, Text: l})
		}
	}
	return out
}
