package media

import (
	"slices"
	"sync"
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// rsBlock is the parities that came for one block, and the peer the last of them came from: what it rebuilds is taken
// as that peer's.
type rsBlock struct {
	parities []*rsParity
	from     types.PeerID
	at       time.Time
}

type rsStream struct {
	units  map[uint32]*fecUnit
	blocks []*rsBlock
}

// rsReceiver keeps recent video fragments and parities per source, and rebuilds what a block misses once it has as
// many parities. Like fecReceiver it checks nothing it rebuilds: that is the unit's seal.
type rsReceiver struct {
	mu      sync.Mutex
	streams map[sourceKey]*rsStream
}

func newRSReceiver() *rsReceiver { return &rsReceiver{streams: map[sourceKey]*rsStream{}} }

func (r *rsReceiver) streamLocked(k sourceKey) *rsStream {
	s := r.streams[k]
	if s == nil {
		s = &rsStream{units: map[uint32]*fecUnit{}}
		r.streams[k] = s
	}
	return s
}

// fragment records a video fragment and returns the wire fragments that waiting parities can now rebuild.
func (r *rsReceiver) fragment(p *MediaPacket, now time.Time) (out []fecRebuilt) {
	k := sourceKey{FrameVideo, p.Broadcaster, p.StreamID}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.streamLocked(k)
	u := s.units[p.Seq]
	if u == nil {
		if len(s.units) >= fecMaxUnits {
			s.expire(now.Add(-fecKeep / 2))
		}
		u = &fecUnit{count: p.FragCount, at: now}
		s.units[p.Seq] = u
	}
	if u.count != p.FragCount {
		return nil
	}
	u.frags[p.FragIdx] = &fecFrag{p.Timestamp, slices.Clone(p.Payload)}
	covers := func(m fecRef) bool { return m.seq == p.Seq && m.idx == p.FragIdx }
	s.blocks = slices.DeleteFunc(s.blocks, func(b *rsBlock) bool {
		if !slices.ContainsFunc(b.parities[0].members, covers) {
			return false
		}
		rebuilt, done := s.repair(k, b)
		out = append(out, rebuilt...)
		return done
	})
	return out
}

// parity records a parity that came from from and returns the wire fragments its block can now be rebuilt of.
func (r *rsReceiver) parity(p *MediaPacket, from types.PeerID, now time.Time) ([]fecRebuilt, error) {
	q, err := rsParse(p.Seq, p.FragIdx, p.FragCount, p.Payload)
	if err != nil {
		return nil, err
	}
	k := sourceKey{FrameVideo, p.Broadcaster, p.StreamID}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.streamLocked(k)
	i := slices.IndexFunc(s.blocks, func(b *rsBlock) bool {
		have := b.parities[0]
		return have.class == q.class && have.m == q.m && len(have.shard) == len(q.shard) && slices.Equal(have.members, q.members)
	})
	b := &rsBlock{at: now}
	if i >= 0 {
		b = s.blocks[i]
		if slices.ContainsFunc(b.parities, func(have *rsParity) bool { return have.j == q.j }) {
			return nil, nil // the first copy of a parity stays
		}
	}
	b.parities, b.from = append(b.parities, q), from
	rebuilt, done := s.repair(k, b)
	switch {
	case done && i >= 0:
		s.blocks = slices.Delete(s.blocks, i, i+1)
	case !done && i < 0:
		if len(s.blocks) >= fecMaxParities {
			s.blocks = slices.Delete(s.blocks, 0, 1)
		}
		s.blocks = append(s.blocks, b)
	}
	return rebuilt, nil
}

// repair rebuilds what b's block misses. done is false while that is more than its parities, so they are worth
// keeping.
func (s *rsStream) repair(k sourceKey, b *rsBlock) (out []fecRebuilt, done bool) {
	members := b.parities[0].members
	have := make([]*fecFrag, len(members))
	for i, m := range members {
		if u := s.units[m.seq]; u != nil {
			if u.count != m.count {
				return nil, true // the parity and the fragments disagree
			}
			have[i] = u.frags[m.idx]
		}
	}
	rebuilt, done := rsRecover(members, have, b.parities)
	for i, m := range members {
		f, ok := rebuilt[i]
		if !ok {
			continue
		}
		raw := (&MediaPacket{Kind: FrameVideo, Seq: m.seq, Timestamp: f.ts, Broadcaster: k.broadcaster, StreamID: k.streamID,
			FragIdx: m.idx, FragCount: m.count, Payload: f.chunk}).Encode()
		out = append(out, fecRebuilt{raw, b.from})
	}
	return out, done
}

// expire drops the units and blocks from before cut.
func (s *rsStream) expire(cut time.Time) {
	for seq, u := range s.units {
		if u.at.Before(cut) {
			delete(s.units, seq)
		}
	}
	s.blocks = slices.DeleteFunc(s.blocks, func(b *rsBlock) bool { return b.at.Before(cut) })
}

// gc drops old fragments and parities, and streams that went silent.
func (r *rsReceiver) gc(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, s := range r.streams {
		s.expire(now.Add(-fecKeep))
		if len(s.units) == 0 && len(s.blocks) == 0 {
			delete(r.streams, k)
		}
	}
}
