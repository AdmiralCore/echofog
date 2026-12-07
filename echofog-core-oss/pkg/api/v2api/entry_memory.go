package v2api

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/entrymem"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The nodes reached before (ENTRY-MEMORY): a way back into the network when no entry node answers.
// Only a node of a trusted source is noted: what the user or the build named, the mailbox relays that hold
// its queues, the relays it has registered at, and what is remembered already. An address a contact gave is none of these,
// and the nodes of contacts and of members of shared groups are left out.

const (
	entryMemoryNamespace = "v2/entrymem"
	// rememberedDials lines are tried in one run.
	rememberedDials = 8
)

// OpenEntryMemory opens the memory kept in the profile of this runtime. One is open at a time: two
// would write over each other.
func OpenEntryMemory(rt *v2node.Runtime) *entrymem.Memory {
	return entrymem.Open(rt.Store(entryMemoryNamespace), rt.Clock().Now)
}

// memoryHost is what the memory needs of the running node.
type memoryHost interface {
	anchors() [][32]byte
	ownServers() map[[32]byte]string
	// card is the card of the device that has a session now.
	card(ctx context.Context, device [32]byte) (*objects.Card, bool)
	// isPerson says that the account (its key) is a contact or a member of a shared group.
	isPerson(account [32]byte) bool
	dial(ctx context.Context, entries []bootstrap.Entry) int
	now() time.Time
}

type runtimeMemory struct {
	rt  *v2node.Runtime
	log *slog.Logger
}

func (h runtimeMemory) anchors() [][32]byte {
	r := h.rt.MailReceiver()
	if r == nil {
		return nil
	}
	var out [][32]byte
	for _, q := range r.Queues() { // an anchor counts once it holds a queue of this node
		out = append(out, q.Relay)
	}
	return out
}

func (h runtimeMemory) ownServers() map[[32]byte]string { return h.rt.OwnServers() }

func (h runtimeMemory) card(ctx context.Context, device [32]byte) (*objects.Card, bool) {
	if _, ok := h.rt.SessionEnd(v2node.DeviceID(device)); !ok {
		return nil, false
	}
	dctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	peer, _, err := h.rt.Session(dctx, v2node.DeviceID(device), v2node.DialOpt{})
	if err != nil {
		return nil, false
	}
	return peer.Card, true
}

func (h runtimeMemory) isPerson(account [32]byte) bool { return h.rt.IsPerson(account) }

func (h runtimeMemory) dial(ctx context.Context, entries []bootstrap.Entry) int {
	joined, _ := dialBootstrapEntries(ctx, &keeperHost{rt: h.rt}, entries, h.log)
	return joined
}

func (h runtimeMemory) now() time.Time { return h.rt.Clock().Now() }

// trustedDevices are the devices that may be remembered, with their role.
func (e *Entry) trustedDevices(anchors [][32]byte) map[[32]byte]string {
	out := map[[32]byte]string{}
	for _, a := range anchors {
		out[a] = entrymem.RoleMailbox
	}
	if e.mem != nil {
		for _, r := range e.mem.List() {
			out[r.Device] = r.Role
		}
	}
	if e.boot == nil {
		return out
	}
	for _, en := range e.boot.Entries() {
		if device, ok := deviceOf(en); ok && !unconsented(en) {
			out[device] = entrymem.RoleEntry
		}
	}
	return out
}

// unconsented is a node from a link that the user has not agreed to connect to.
func unconsented(en bootstrap.Entry) bool { return en.FromLink && !en.Consented }

// Memory is the memory of the service; nil when there is none (anonymous mode, no stack).
func (e *Entry) Memory() *entrymem.Memory { return e.mem }

func deviceOf(en bootstrap.Entry) ([32]byte, bool) {
	switch {
	case en.Kind == bootstrap.KindCard && en.Card != nil:
		return en.Card.DeviceID, true
	case en.Kind == bootstrap.KindDevice:
		return en.Device, true
	}
	return [32]byte{}, false
}

// linkedOnly are the devices that only a link named, without consent: they are not kept.
func (e *Entry) linkedOnly() map[[32]byte]bool {
	out := map[[32]byte]bool{}
	if e.boot == nil {
		return out
	}
	entries := e.boot.Entries()
	for _, en := range entries {
		if device, ok := deviceOf(en); ok && unconsented(en) {
			out[device] = true
		}
	}
	for _, en := range entries {
		if device, ok := deviceOf(en); ok && !unconsented(en) {
			delete(out, device)
		}
	}
	return out
}

// rememberedEntries reads the remembered lines one by one, so that one that does not read costs only
// itself. They get no exemption of the user's own entries (bootstrap.Entry.Remembered).
func rememberedEntries(lines []entrymem.Line, now time.Time) []bootstrap.Entry {
	var out []bootstrap.Entry
	for _, l := range lines {
		es, err := bootstrap.Parse(l.Text, now)
		if err != nil {
			continue
		}
		for _, en := range es {
			en.Remembered = true
			out = append(out, en)
		}
	}
	return out
}

// Remember notes the trusted nodes that have a session now.
func (e *Entry) Remember(ctx context.Context) {
	if e.mem == nil || e.kept == nil {
		return
	}
	trusted := e.trustedDevices(e.kept.anchors())
	for device, role := range e.kept.ownServers() {
		if _, ok := trusted[device]; !ok {
			trusted[device] = role
		}
	}
	linked := e.linkedOnly()
	for device, role := range trusted {
		if linked[device] {
			continue
		}
		if card, ok := e.kept.card(ctx, device); ok && !e.kept.isPerson([32]byte(card.Account.Key())) {
			e.mem.Note(card, role)
		}
	}
}

// DialRemembered dials the nodes reached before and says how many answered. They get no exemption of
// the user's own entries: the country policy holds for them.
func (e *Entry) DialRemembered(ctx context.Context) int {
	if e.mem == nil || e.kept == nil {
		return 0
	}
	// Somebody may have become a contact or a member since the record was written, and a dial of a line knows no card.
	lines := slices.DeleteFunc(e.mem.Lines(), func(l entrymem.Line) bool { return e.kept.isPerson(l.Account) })
	if len(lines) > rememberedDials {
		lines = lines[:rememberedDials]
	}
	entries := rememberedEntries(lines, e.kept.now())
	if len(entries) == 0 {
		return 0
	}
	joined := e.kept.dial(ctx, entries)
	if joined == 0 {
		for _, l := range lines {
			e.mem.Failed(l.Device)
		}
		return 0
	}
	e.Remember(ctx)
	return joined
}

// Remembered is what the node keeps for the days its entries are silent.
func (e *Entry) Remembered() []entrymem.Remembered {
	if e.mem == nil {
		return nil
	}
	return e.mem.List()
}

// FillMemory puts the remembered nodes on the entry-node screen.
func (e *Entry) FillMemory(st *BootstrapStatus) {
	for _, r := range e.Remembered() {
		st.Remembered = append(st.Remembered, RememberedNode{ID: hex.EncodeToString(r.Device[:]), Role: r.Role, LastOK: r.LastOK.Unix()})
	}
	_, st.ViaRemembered = e.standIn()
}

// ForgetRemembered forgets the node of this ID, or every one for "".
func (e *Entry) ForgetRemembered(id string) error {
	if id == "" {
		for _, r := range e.Remembered() {
			e.Forget(r.Device)
		}
		return nil
	}
	raw, err := hex.DecodeString(id)
	if err != nil || len(raw) != 32 {
		return errors.New("entry memory: not a node")
	}
	e.Forget([32]byte(raw))
	return nil
}

// Forget removes a remembered node.
func (e *Entry) Forget(device [32]byte) {
	if e.mem != nil {
		e.mem.Forget(device)
	}
}
