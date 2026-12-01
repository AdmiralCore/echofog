package access

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"time"
)

// Group is a group pass (drafts/reach-card.md §7.2): multi-use, bound to one space, never
// exchanged for a personal pass. The runtime admits it only for a current member of the space.
const Group Kind = 3

const (
	groupPrefix = "g/"
	// maxSpace bounds the name of a space.
	maxSpace = 128
	// maxGroupPasses bounds the group passes kept: one or two live ones per space.
	maxGroupPasses = 2048
)

// groupRecord is one group pass. A revoked one is deleted: nothing answers for it any more.
type groupRecord struct {
	PassID  PassID
	Secret  []byte
	Created int64
	Expires int64
	Space   string
	// Card is the invitation card of this device for the pass, as a reach record carries it.
	Card []byte
}

func groupActive(r *groupRecord, now time.Time) bool {
	return len(r.Secret) == secretLen && unix(now) < r.Expires
}

func groupKey(id PassID) []byte { return append([]byte(groupPrefix), id[:]...) }

func encodeGroup(r *groupRecord) []byte {
	out := []byte{stateVersion}
	out = append(out, r.PassID[:]...)
	out = append(out, r.Secret...)
	out = binary.BigEndian.AppendUint64(out, uint64(r.Created))
	out = binary.BigEndian.AppendUint64(out, uint64(r.Expires))
	out = putBytes(out, []byte(r.Space))
	return putBytes(out, r.Card)
}

func decodeGroup(b []byte) (*groupRecord, error) {
	d := decoder{b: b}
	if d.u8() != stateVersion {
		return nil, errState("version")
	}
	r := &groupRecord{}
	copy(r.PassID[:], d.n(8))
	r.Secret = append([]byte(nil), d.n(secretLen)...)
	r.Created = int64(d.u64())
	r.Expires = int64(d.u64())
	space, ok1 := d.bytes(maxSpace)
	card, ok2 := d.bytes(maxInvitationCard)
	if !ok1 || !ok2 {
		return nil, errState("group pass")
	}
	r.Space, r.Card = string(space), card
	return r, d.done()
}

// loadGroups restores the group passes; a record this version cannot read stops admitting.
func (m *Manager) loadGroups() error {
	entries, err := scanAll(m.kv, []byte(groupPrefix))
	if err != nil {
		return fmt.Errorf("%w: group passes: %v", ErrState, err)
	}
	for _, e := range entries {
		rec, err := decodeGroup(e.Value)
		if err != nil || len(e.Key) != len(groupPrefix)+8 || !bytesEqual(e.Key[len(groupPrefix):], rec.PassID[:]) {
			continue
		}
		m.groups[rec.PassID] = rec
	}
	return nil
}

// dropGroupLocked deletes a group pass: it stops admitting at once.
func (m *Manager) dropGroupLocked(r *groupRecord) error {
	wipe(r.Secret)
	delete(m.groups, r.PassID)
	if err := m.kv.Delete(groupKey(r.PassID)); err != nil {
		return fmt.Errorf("%w: delete group pass: %v", ErrState, err)
	}
	return nil
}

// GroupPass returns this node's pass for a space, making one when there is none that stays valid
// for StandingRenewBefore; an older one stays valid to its own end, so that members who have not
// seen the new record yet still reach this node. Its Card is the invitation card a reach record
// carries. A node with a listener has none.
func (m *Manager) GroupPass(ctx context.Context, space string) (Info, error) {
	if space == "" || len(space) > maxSpace {
		return Info{}, fmt.Errorf("%w: space name", ErrConfig)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Info{}, ErrClosed
	}
	if !m.noListener {
		return Info{}, fmt.Errorf("%w: a node with a listener has no group pass", ErrConfig)
	}
	now := m.clk.Now()
	var best *groupRecord
	var old []*groupRecord
	for _, r := range m.groups {
		if !groupActive(r, now) {
			old = append(old, r)
			continue
		}
		if r.Space == space && r.Expires-unix(now) >= int64(StandingRenewBefore/time.Second) && (best == nil || r.Expires > best.Expires) {
			best = r
		}
	}
	for _, r := range old {
		if err := m.dropGroupLocked(r); err != nil {
			return Info{}, err
		}
	}
	if best == nil {
		if len(m.groups) >= maxGroupPasses {
			return Info{}, ErrLimit
		}
		secret, pid, err := m.newPassIDLocked()
		if err != nil {
			return Info{}, err
		}
		ic, card, err := m.issueAddresslessCardLocked(ctx, pid, now)
		if err != nil {
			wipe(secret)
			return Info{}, err
		}
		rec := &groupRecord{PassID: pid, Secret: secret, Created: unix(now), Expires: int64(card.Env.NotAfter),
			Space: space, Card: append([]byte(nil), ic.Envelope...)}
		if err := m.kv.Put(groupKey(pid), encodeGroup(rec)); err != nil {
			wipe(secret)
			return Info{}, fmt.Errorf("%w: save group pass: %v", ErrState, err)
		}
		m.groups[pid] = rec
		best = rec
	}
	return m.infoGroupLocked(best, now), nil
}

// RotateGroup revokes every group pass of a space at once; the next GroupPass makes a new one.
func (m *Manager) RotateGroup(space string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	var errs []error
	for _, r := range m.groups {
		if r.Space == space {
			errs = append(errs, m.dropGroupLocked(r))
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) infoGroupLocked(r *groupRecord, now time.Time) Info {
	in := Info{ID: r.PassID, Kind: Group, Secret: append([]byte(nil), r.Secret...), Created: time.Unix(r.Created, 0),
		AccessExpires: time.Unix(r.Expires, 0), Card: append([]byte(nil), r.Card...), Space: r.Space, State: Active}
	if !groupActive(r, now) {
		in.State = Expired
	}
	return in
}

// activeGroupsLocked are the live group passes, in a stable order.
func (m *Manager) activeGroupsLocked(now time.Time) []*groupRecord {
	var out []*groupRecord
	for _, r := range m.groups {
		if groupActive(r, now) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Created != out[j].Created {
			return out[i].Created > out[j].Created
		}
		return bytesCompare(out[i].PassID[:], out[j].PassID[:]) < 0
	})
	return out
}
