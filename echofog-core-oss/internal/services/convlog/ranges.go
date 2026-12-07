package convlog

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// Comparing a log with many authors (services.md §11.4). A Want names every author, some 56 bytes each: past a few
// hundred it is too large for a message. Such a log is not asked for whole. Its Hello carries a digest for each of 64
// buckets of authors, the other side asks only for the buckets that differ, and a Want names a range of authors and is
// cut into parts of wantPart bytes.

const (
	// wantPart bounds the authors one Want names, so that the message stays under 16 KiB.
	wantPart = 15 << 10
	// buckets of authors: an author belongs to the one its first 6 bits give.
	buckets      = 64
	bucketBits   = 2 // 8 - log2(buckets)
	bucketsBytes = buckets * stateLen
)

// authorRange is from <= author < to by bytes; an empty bound is none.
type authorRange struct{ from, to []byte }

func (r authorRange) whole() bool { return len(r.from) == 0 && len(r.to) == 0 }

func (r authorRange) has(author []byte) bool {
	return bytes.Compare(author, r.from) >= 0 && (len(r.to) == 0 || bytes.Compare(author, r.to) < 0)
}

// hasHex says whether the range holds a writer: its author, whatever the lane.
func (r authorRange) hasHex(writer string) bool {
	author, _ := splitWriter(writer)
	b, err := hex.DecodeString(author)
	return err == nil && r.has(b)
}

// size is what the range takes in a message.
func (r authorRange) size() int {
	n := 0
	for _, b := range [][]byte{r.from, r.to} {
		if len(b) > 0 {
			n += protowire.SizeTag(3) + protowire.SizeBytes(len(b))
		}
	}
	return n
}

// haveOf is what a Want says of one writer, an author in one lane; nil for one that cannot be named. floors (Meta.bareFloors) makes it ask
// again from below a tombstone that nothing has confirmed.
func haveOf(meta *Meta, tips map[string]*authorTips, floors map[string]uint64, writer string) *Have {
	author, lane := splitWriter(writer)
	b, err := hex.DecodeString(author)
	l, err2 := hex.DecodeString(lane)
	if err != nil || err2 != nil {
		return nil
	}
	have := &Have{Author: b, Lane: l, Seq: haveSeq(meta, floors, writer), State: tips[writer].state()}
	var gaps []chainHash
	if t := tips[writer]; t != nil {
		gaps = t.gaps
	}
	for _, h := range gaps {
		if len(have.Missing) == maxMissing {
			break
		}
		have.Missing = append(have.Missing, append([]byte(nil), h[:]...))
	}
	return have
}

func haveSize(h *Have) int { return protowire.SizeTag(2) + protowire.SizeBytes(proto.Size(h)) }

// large says whether the log has more authors than one Want names.
func large(meta *Meta, tips map[string]*authorTips) bool {
	n := 0
	for _, author := range authorsOf(meta, tips) {
		if h := haveOf(meta, tips, nil, author); h != nil {
			if n += haveSize(h); n > wantPart {
				return true
			}
		}
	}
	return false
}

// missingPerAuthor is what an author whose lanes together take more than a part keeps of the events asked for by hash,
// over all its lanes: the others are asked for once these have come.
const missingPerAuthor = 256

// wantParts asks for the authors of r, in as many Wants as it takes; together their ranges make r. The lanes of an
// author stay in one part: a range goes by authors, and a lane it covers and does not name is sent from its start.
func wantParts(c Conv, meta *Meta, tips map[string]*authorTips, floors map[string]uint64, r authorRange) []*Sync {
	var out []*Sync
	part := &Want{Conv: append([]byte(nil), c.ID[:]...), From: r.from}
	size := 0
	flush := func(to []byte) {
		part.To = to
		out = append(out, &Sync{M: &Sync_Want{Want: part}})
		part = &Want{Conv: append([]byte(nil), c.ID[:]...), From: to}
		size = 0
	}
	var lanes []*Have // of one author
	add := func() {
		if len(lanes) == 0 {
			return
		}
		n := 0
		for _, h := range lanes {
			n += haveSize(h)
		}
		if n > wantPart {
			n = 0
			for _, h := range lanes {
				h.Missing = h.Missing[:min(len(h.Missing), missingPerAuthor/len(lanes))]
				n += haveSize(h)
			}
		}
		if size+n > wantPart && len(part.Have) > 0 {
			flush(lanes[0].Author)
		}
		part.Have = append(part.Have, lanes...)
		size += n
		lanes = nil
	}
	for _, writer := range authorsOf(meta, tips) { // ascending, so the lanes of an author follow one another
		h := haveOf(meta, tips, floors, writer)
		if h == nil || !r.has(h.Author) {
			continue
		}
		if len(lanes) > 0 && !bytes.Equal(lanes[0].Author, h.Author) {
			add()
		}
		lanes = append(lanes, h)
	}
	add()
	flush(r.to)
	return out
}

// bucketDigests is the digest of each bucket of authors, one after the other; a bucket with none is zeros.
func bucketDigests(meta *Meta, tips map[string]*authorTips) []byte {
	var hs [buckets][]byte
	// as in digestOf: a bucket with an unconfirmed tombstone differs from a full copy
	floors := meta.bareFloors()
	for _, a := range authorsOf(meta, tips) { // ascending, so each bucket is hashed in order
		b, err := hex.DecodeString(a)
		if err != nil || len(b) == 0 {
			continue
		}
		i := b[0] >> bucketBits
		hs[i] = append(hs[i], a...)
		hs[i] = binary.BigEndian.AppendUint64(hs[i], meta.VV[a])
		hs[i] = append(hs[i], tips[a].state()...)
		if f, ok := floors[a]; ok {
			hs[i] = binary.BigEndian.AppendUint64(append(hs[i], '?'), f)
		}
	}
	out := make([]byte, bucketsBytes)
	for i, h := range hs {
		if h != nil {
			sum := sha256.Sum256(h)
			copy(out[i*stateLen:], sum[:stateLen])
		}
	}
	return out
}

// differing are the ranges of authors of the buckets whose digests differ, neighbours joined.
func differing(ours, theirs []byte) []authorRange {
	var out []authorRange
	open := false
	for i := 0; i < buckets; i++ {
		same := bytes.Equal(ours[i*stateLen:(i+1)*stateLen], theirs[i*stateLen:(i+1)*stateLen])
		switch {
		case !same && !open:
			r := authorRange{}
			if i > 0 {
				r.from = []byte{byte(i << bucketBits)}
			}
			out, open = append(out, r), true
		case same && open:
			out[len(out)-1].to = []byte{byte(i << bucketBits)}
			open = false
		}
	}
	return out
}

// helloItem is what this node says of c: its digest, and for a large log, or when asked in return, the buckets.
func helloItem(c Conv, meta *Meta, tips map[string]*authorTips, reply bool) *HelloItem {
	id := c.ID
	it := &HelloItem{Conv: id[:], Digest: digestOf(meta, tips), Reply: reply}
	if reply || large(meta, tips) {
		it.Buckets = bucketDigests(meta, tips)
	}
	return it
}

func helloOf(it *HelloItem) *Sync {
	return &Sync{M: &Sync_Hello{Hello: &Hello{Items: []*HelloItem{it}}}}
}

// answerHello is what a Hello about c is answered with. The other side's buckets say what to ask it for; with none, a
// small log asks for the whole and a large one asks the other side for its buckets. It is not called back and forth: a
// Hello sent in return never asks for another.
func answerHello(c Conv, meta *Meta, tips map[string]*authorTips, floors map[string]uint64, it *HelloItem) []*Sync {
	same := bytes.Equal(digestOf(meta, tips), it.Digest)
	var out []*Sync
	if it.Reply {
		// the one who asked pulls what it lacks by our buckets, and learns that we are here
		own := helloItem(c, meta, tips, false)
		own.Buckets = bucketDigests(meta, tips)
		out = append(out, helloOf(own))
	}
	if same {
		return out
	}
	switch {
	case len(it.Buckets) == bucketsBytes:
		for _, r := range differing(bucketDigests(meta, tips), it.Buckets) {
			out = append(out, wantParts(c, meta, tips, floors, r)...)
		}
	case !large(meta, tips):
		out = append(out, wantOf(c, meta, tips, floors))
	case !it.Reply:
		out = append(out, helloOf(helloItem(c, meta, tips, true)))
	}
	return out
}

// askFor is how a node learns what it lacks in c: a Want of the whole, or for a large log its Hello, to be answered
// with the other side's buckets.
func askFor(c Conv, meta *Meta, tips map[string]*authorTips, floors map[string]uint64) *Sync {
	if large(meta, tips) {
		return helloOf(helloItem(c, meta, tips, true))
	}
	return wantOf(c, meta, tips, floors)
}

// Ask is what a node sends to learn what it lacks in c.
func (l *Log) Ask(c Conv) *Sync {
	l.heal(c)
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	meta := l.loadMeta(bc, c)
	return askFor(c, meta, l.tips(bc), meta.bareFloors())
}

// Large says whether c has more authors than one Want names.
func (l *Log) Large(c Conv) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	return large(l.loadMeta(bc, c), l.tips(bc))
}
