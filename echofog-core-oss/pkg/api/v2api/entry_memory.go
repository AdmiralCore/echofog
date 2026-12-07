package v2api

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/entrymem"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
)

// The nodes reached before (ENTRY-MEMORY): a way back into the network when no entry node answers.
// Only a node of a trusted source is noted: what the user or the build named, the own mailbox relays,
// the public servers this node has dialed for itself, and what is remembered already. An address a contact gave is none of these.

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
	if e.mem == nil || e.rt == nil {
		return
	}
	var anchors [][32]byte
	if r := e.rt.MailReceiver(); r != nil {
		anchors = r.Anchors()
	}
	trusted := e.trustedDevices(anchors)
	for device, role := range e.rt.OwnServers() {
		if _, ok := trusted[device]; !ok {
			trusted[device] = role
		}
	}
	linked := e.linkedOnly()
	for device, role := range trusted {
		if _, ok := e.rt.SessionEnd(v2node.DeviceID(device)); !ok || linked[device] {
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, time.Second)
		peer, _, err := e.rt.Session(dctx, v2node.DeviceID(device), v2node.DialOpt{})
		cancel()
		if err == nil {
			e.mem.Note(peer.Card, role)
		}
	}
}

// DialRemembered dials the nodes reached before and says how many answered. They get no exemption of
// the user's own entries: the country policy holds for them.
func (e *Entry) DialRemembered(ctx context.Context) int {
	if e.mem == nil || e.rt == nil {
		return 0
	}
	lines := e.mem.Lines()
	if len(lines) > rememberedDials {
		lines = lines[:rememberedDials]
	}
	entries := rememberedEntries(lines, e.rt.Clock().Now())
	if len(entries) == 0 {
		return 0
	}
	joined, _ := dialBootstrapEntries(ctx, &keeperHost{rt: e.rt}, entries, e.log)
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
