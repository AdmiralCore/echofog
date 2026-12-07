package convlog

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"

	"github.com/echofog/echofog-core/internal/storage"
)

// A rebuild computes a conversation's views again from its stored events, in log order. It runs
// when a membership change arrives that sits before events already applied: what those events
// were allowed to do may have changed. The events themselves (and the legacy history) are kept;
// only what is derived from them is written again. Membership changes are rare, so is this.

// rebuildBatch bounds the writes of one storage transaction during a rebuild.
const rebuildBatch = 2000

// entryOverhead is what an entry costs a transaction beyond its key and value: a storage's key prefix, sealing and
// bookkeeping.
const entryOverhead = 128

type storedEvent struct {
	e    *Event
	id   EventID
	raw  []byte
	fork bool
}

// RebuildIfNeeded runs a pending rebuild of c (one that sync deferred to the end of its page).
func (l *Log) RebuildIfNeeded(c Conv) {
	l.heal(c)
	l.mu.Lock()
	bc := l.bc(c.ID)
	var ch *Change
	if l.st.Exists(metaKey(bc)) {
		if m := l.loadMeta(bc, c); m.Rebuild || m.futureDue(l.now().UnixMilli()) {
			l.dueAt.Delete(bc) // the rebuild notes again what still waits
			ch, _ = l.rebuildLocked(c, bc)
		}
	}
	l.mu.Unlock()
	l.notify(ch)
}

// writeChunked writes a lot in several transactions, each below rebuildBatch entries and below what the storage
// takes in one. It is for what can be run again from the start after a stop: only the writer's last record says
// the work is done.
func (l *Log) writeChunked(sets []storage.Entry, dels [][]byte) error {
	maxBytes, maxEntries := 0, rebuildBatch
	if lim, ok := l.st.(storage.BatchLimiter); ok {
		b, n := lim.BatchLimit()
		maxBytes = b
		if n > 0 {
			maxEntries = min(maxEntries, n)
		}
	}
	// cut says how many of n items, of the given sizes, one transaction takes: at least one
	cut := func(n int, size func(i int) int) int {
		k, total := 0, 0
		for k < n && k < maxEntries {
			total += size(k) + entryOverhead
			if k > 0 && maxBytes > 0 && total > maxBytes {
				break
			}
			k++
		}
		return k
	}
	for len(dels) > 0 {
		n := cut(len(dels), func(i int) int { return len(dels[i]) })
		if err := storage.WriteBatch(l.st, nil, dels[:n]); err != nil {
			return err
		}
		dels = dels[n:]
	}
	for len(sets) > 0 {
		n := cut(len(sets), func(i int) int { return len(sets[i].Key) + len(sets[i].Value) })
		if err := storage.WriteBatch(l.st, sets[:n], nil); err != nil {
			return err
		}
		sets = sets[n:]
	}
	return nil
}

// rebuildLocked recomputes every view of c. Call with l.mu held. The meta keeps Rebuild set until
// the last write, so a crash in between rebuilds again on the next membership event or sync.
func (l *Log) rebuildLocked(c Conv, bc string) (*Change, error) {
	l.views.Lock()
	defer l.views.Unlock()
	old := l.loadMeta(bc, c)
	old.Rebuild = true
	if raw, err := json.Marshal(old); err == nil {
		_ = l.st.Set(metaKey(bc), raw)
	}

	// the stored events, main and forked
	var evs []storedEvent
	collect := func(prefix []byte, fork bool) error {
		entries, err := l.st.FindValues(prefix, 0)
		if err != nil {
			return err
		}
		for _, en := range entries {
			e, id, err := Decode(en.Value)
			if err != nil {
				// left under its key, the copy a peer hands over would look like a second event under its number
				if _, ok := l.st.(storage.Salvager); ok {
					if err := l.quarantine(bc, en); err != nil {
						return err
					}
				}
				continue
			}
			evs = append(evs, storedEvent{e: e, id: id, raw: en.Value, fork: fork})
		}
		return nil
	}
	if err := collect(bs(pfxEvent+bc+"/"), false); err != nil {
		return nil, err
	}
	if err := collect(forkPrefix(bc), true); err != nil {
		return nil, err
	}
	// log order, except that nothing comes before the message it acts on (an author may date it so)
	msgs := map[string]pos{}
	for _, se := range evs {
		if se.e.Kind == KindMsg {
			msgs[se.id.String()] = pos{se.e.Lamport, se.id.String()}
		}
	}
	place := func(se storedEvent) (pos, bool) {
		p := pos{se.e.Lamport, se.id.String()}
		if len(se.e.Target) > 0 {
			if m, ok := msgs[hexRef(se.e.Target)]; ok && p.less(m) {
				return m, true
			}
		}
		return p, false
	}
	sort.Slice(evs, func(i, j int) bool {
		a, after := place(evs[i])
		b, bAfter := place(evs[j])
		if a != b {
			return a.less(b)
		}
		if after != bAfter {
			return bAfter
		}
		return evs[i].id.String() < evs[j].id.String()
	})

	// the legacy history has no events: keep its messages and their places, without the
	// operations on them (the replay applies those again)
	legacy := map[string]*View{}
	if entries, err := l.st.FindValues(bs(pfxView+bc+"/"), 0); err == nil {
		for _, en := range entries {
			var v View
			if json.Unmarshal(en.Value, &v) == nil && v.Legacy && v.Present {
				v.Edits, v.EditRefs, v.Deletes, v.Reacts, v.Pin, v.ThreadTitle = nil, nil, nil, nil, nil, nil
				v.Votes, v.Closes, v.Aside = nil, nil, nil
				v.Replies, v.LastReplyTS = 0, 0
				legacy[v.ID] = &v
			}
		}
	}
	var dels [][]byte
	var legacyOrder []storage.Entry
	for _, pfx := range [][]byte{bs(pfxView + bc + "/"), bs(pfxThread + bc + "/"), bs(pfxPin + bc + "/"), bs(pfxIndex + bc + "/"),
		bs(pfxChanO + bc + "/"), bs(tipPrefix(bc)), bs(pfxAtt + bc + "/"), bs(pfxPixel + bc + "/"), bs(pfxAva + bc + "/"), reachPrefix(bc), memberKeysPrefix(bc), channelPrefix(bc), bs(pfxPark + bc + "/"), profileKey(bc), soundKey(bc), groupMetaKey(bc), groupLookKey(bc), devicePrefix(bc)} {
		entries, err := l.st.FindValues(pfx, 0)
		if err != nil {
			return nil, err
		}
		for _, en := range entries {
			if v, ok := legacy[strings.TrimPrefix(string(en.Key), string(bs(pfxView+bc+"/")))]; ok && v != nil && hasPrefix(en.Key, bs(pfxView+bc+"/")) {
				continue // it has no events to come back from: rewritten below, never deleted first
			}
			dels = append(dels, en.Key)
		}
	}
	if entries, err := l.st.FindValues(orderPrefix(bc), 0); err == nil {
		for _, en := range entries {
			if _, ok := legacy[string(en.Value)]; ok {
				legacyOrder = append(legacyOrder, en)
				continue
			}
			dels = append(dels, en.Key)
		}
	}
	if err := l.writeChunked(nil, dels); err != nil {
		return nil, err
	}

	meta := newMeta(c)
	meta.ReadLamport, meta.Clean = old.ReadLamport, old.Clean
	meta.ownChain, meta.OwnLanes = old.ownChain, old.OwnLanes
	for id, st := range old.Chans {
		meta.chan_(id).ReadLamport = st.ReadLamport
	}
	t := l.newTxn(c, bc, meta)
	t.synced = true // the unread count is computed afresh below
	for id, v := range legacy {
		t.views[id] = v
		t.order = append(t.order, id)
		if v.Lamport > meta.MaxLamport {
			meta.MaxLamport = v.Lamport
		}
	}
	delete(l.members, bc)    // loaded again from the stored membership events
	for _, se := range evs { // a record counts wherever it stands, so all are known before the first event is weighed
		if c.Kind != KindGroup || se.e.Kind != KindDevices {
			continue
		}
		if r, err := readRecord(se.e); err == nil && l.recordAllowed(c, bc, se.e, r) && l.membersOf(bc).follows(r) {
			l.membersOf(bc).addRecord(r)
		}
	}
	for _, se := range evs {
		mode := modeReplay
		if se.fork {
			mode = modeReplayFork
		}
		err := l.apply(t, se.e, se.id, se.raw, false, mode)
		rejected := err != nil
		if rejected && len(se.e.Target) > 0 {
			slog.Debug("convlog: an operation on a message does not count", "conv", c.ID.String()[:8],
				"kind", se.e.Kind, "event", se.id.String(), "reason", err)
		}
		if rejected {
			if se.e.Kind == KindPixel {
				if meta.Pixels == nil {
					meta.Pixels = map[string]uint32{}
				}
				meta.Pixels[peerHex(AuthorID(se.e))]++
			}
			l.keep(t, se.e, se.id.String(), se.raw, se.raw, mode)
			if err != ErrClock && err != ErrFuture && se.e.Lamport > meta.HeldLamport {
				meta.HeldLamport = se.e.Lamport
			}
			if err == ErrFuture {
				meta.holdUntil(se.e.TsMs)
				l.dueAt.Store(bc, meta.FutureDue)
			}
		}
		t.put(indexKey(bc, se.id.String()), l.marker(se.e, rejected))
	}
	// a legacy message posted live in a channel or a thread (a file) keeps its place there
	for id, v := range legacy {
		switch {
		case v.Thread != "":
			t.put(threadKey(bc, v.Thread, v.Lamport, id), []byte(id))
			root := t.view(v.Thread)
			root.Replies++
			if v.TS > root.LastReplyTS {
				root.LastReplyTS = v.TS
			}
			t.touch(v.Thread)
		case v.Channel != "":
			t.put(chanOrderKey(bc, v.Channel, v.Lamport, id), []byte(id))
			st := meta.chan_(v.Channel)
			if v.Lamport >= st.LastLamport {
				st.LastLamport, st.LastID, st.LastTS = v.Lamport, id, v.TS
			}
			if v.Lamport >= meta.LastLamport {
				meta.LastLamport, meta.LastID, meta.LastTS = v.Lamport, id, v.TS
			}
		}
	}
	// pins from the final views: one transaction of puts and deletes would not keep their order
	kept := t.sets[:0]
	for _, en := range t.sets {
		if !hasPrefix(en.Key, pinPrefix(bc)) {
			kept = append(kept, en)
		}
	}
	t.sets = append(kept, legacyOrder...)
	for _, id := range t.order {
		v := t.views[id]
		if del, _ := v.deleted(); v.Present && !del && v.Pin != nil && v.Pin.On {
			t.put(pinKey(bc, id), []byte(id))
		}
	}
	t.dels = nil
	if meta.LastID == "" {
		for id, v := range legacy {
			if meta.LastID == "" || v.TS > meta.LastTS {
				meta.LastID, meta.LastTS = id, v.TS
			}
		}
	}
	meta.Rebuild = false

	sets := append([]storage.Entry(nil), t.sets...)
	for _, id := range t.order {
		raw, err := json.Marshal(t.views[id])
		if err != nil {
			return nil, err
		}
		sets = append(sets, storage.Entry{Key: viewKey(bc, id), Value: raw})
	}
	if err := l.writeChunked(sets, t.dels); err != nil {
		return nil, err
	}
	l.countUnread(bc, meta)
	for id, st := range meta.Chans {
		st.Unread, st.Mentions = l.countAbove(chanOrderPrefix(bc, id), st.ReadLamport, bc, meta.Conv)
		var inThreads int
		inThreads, st.ThreadMentions = aboveRead(st.ThreadMentions, st.ReadLamport)
		st.Mentions += inThreads
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	if err := l.st.Set(metaKey(bc), raw); err != nil {
		return nil, err
	}
	// the app reloads the whole conversation: every message may have changed
	return &Change{Conv: c, Meta: *meta, Rebuilt: true, Rev: l.nextRev(), Pixels: true}, nil
}

func hasPrefix(b, p []byte) bool { return bytes.HasPrefix(b, p) }

// countUnread sets meta.Unread to the top-level messages of others above the read point.
func (l *Log) countUnread(bc string, meta *Meta) {
	entries, err := l.st.FindValuesSeek(orderPrefix(bc), orderPrefix(bc), 10000)
	if err != nil {
		return
	}
	n, named := 0, 0
	p := len(orderPrefix(bc))
	for _, e := range entries {
		if len(e.Key) < p+8 {
			continue
		}
		if ^binary.BigEndian.Uint64(e.Key[p:p+8]) <= meta.ReadLamport {
			break
		}
		if m, ok := l.render(bc, meta.Conv, string(e.Value)); ok && !m.Mine && !m.Silent {
			n++
			if m.Mentioned {
				named++
			}
		}
	}
	inThreads, kept := aboveRead(meta.ThreadMentions, meta.ReadLamport)
	meta.Unread, meta.Mentions, meta.ThreadMentions = n, named+inThreads, kept
}
