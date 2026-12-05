// Command fecsim counts, on frame-size traces and models of packet loss, how many frames parity alone does not repair:
// the stream's XOR groups as they are sent today (internal/services/call/media/fec.go) against Reed-Solomon parity per
// frame. A research tool; nothing of the product imports it.
//
//	go run ./tools/fecsim -minutes 30 trace.json ...
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
)

const (
	packetBytes = 1150 // frame bytes one packet carries (an RTP packet of 1200 less its headers)

	// the stream's XOR parity as it is today
	xorLanes    = 4
	xorGroup    = 10
	xorKeyGroup = 4
	xorAge      = 0.1 // seconds

	rsBlock = 200 // data packets of one Reed-Solomon block: with its parity it fits the 255 of GF(256)
)

type frame struct {
	Bytes int
	Key   bool
}

func (f frame) packets() int { return max(1, (f.Bytes+packetBytes-1)/packetBytes) }

// loss says for every packet put on the wire, in order, whether it is lost.
type loss interface{ Lost() bool }

type gilbert struct {
	toBad, toGood, inBad, inGood float64
	bad                          bool
	r                            *rand.Rand
}

func (g *gilbert) Lost() bool {
	if g.bad {
		g.bad = g.r.Float64() >= g.toGood
	} else {
		g.bad = g.r.Float64() < g.toBad
	}
	if g.bad {
		return g.r.Float64() < g.inBad
	}
	return g.r.Float64() < g.inGood
}

// gilbertAvg is a two-state channel that loses everything while bad: avg of all packets, in bursts of burst on average.
func gilbertAvg(avg, burst float64, seed int64) loss {
	back := 1 / burst
	return &gilbert{toBad: back * avg / (1 - avg), toGood: back, inBad: 1, r: rand.New(rand.NewSource(seed))}
}

type independent struct {
	p float64
	r *rand.Rand
}

func (c *independent) Lost() bool { return c.r.Float64() < c.p }

func iid(p float64, seed int64) loss { return &independent{p, rand.New(rand.NewSource(seed))} }

// result counts a run: frames, frames with a packet parity did not bring back, packets of data and of parity, data
// packets still missing.
type result struct {
	Frames, Broken       int
	Data, Parity, Missed int
}

func (r result) count(missing []int) result {
	for _, m := range missing {
		r.Frames++
		if m > 0 {
			r.Broken++
			r.Missed += m
		}
	}
	return r
}

type member struct {
	frame int
	lost  bool
}

type group struct {
	members []member
	key     bool
	start   float64
}

// simXOR sends the frames as the stream does: one packet at a time, dealt to four groups in turn; a group's parity
// follows the packet that filled it (10, or 4 once it holds part of a keyframe) or that found it older than 100 ms.
// A group that lost exactly one packet and got its parity is whole.
func simXOR(frames []frame, fps int, ch loss) result {
	var r result
	missing := make([]int, len(frames))
	var lanes [xorLanes]*group
	closeGroup := func(g *group) {
		r.Parity++
		parityLost := ch.Lost()
		var gone []int
		for _, m := range g.members {
			if m.lost {
				gone = append(gone, m.frame)
			}
		}
		if len(gone) == 1 && !parityLost {
			return
		}
		for _, f := range gone {
			missing[f]++
		}
	}
	next := 0
	for i, f := range frames {
		now := float64(i) / float64(fps)
		for p := 0; p < f.packets(); p++ {
			lane := next % xorLanes
			next++
			if g := lanes[lane]; g != nil && now-g.start > xorAge {
				closeGroup(g)
				lanes[lane] = nil
			}
			g := lanes[lane]
			if g == nil {
				g = &group{start: now}
				lanes[lane] = g
			}
			r.Data++
			g.members = append(g.members, member{i, ch.Lost()})
			g.key = g.key || f.Key
			want := xorGroup
			if g.key {
				want = xorKeyGroup
			}
			if len(g.members) >= want {
				closeGroup(g)
				lanes[lane] = nil
			}
		}
	}
	for _, g := range lanes {
		if g != nil {
			closeGroup(g)
		}
	}
	return r.count(missing)
}

// sendRS sends one frame with parity at ratio of its packets, rounded up, in blocks of its own: a block that lost no
// more packets than it has parity is whole (a maximum distance separable code). It returns data, parity, data packets
// missing and all packets lost.
func sendRS(f frame, ratio float64, ch loss) (data, parity, missed, lost int) {
	k := f.packets()
	blocks := (k + rsBlock - 1) / rsBlock
	for b := 0; b < blocks; b++ {
		kb := k / blocks
		if b < k%blocks {
			kb++
		}
		m := 0
		if ratio > 0 {
			m = int(math.Ceil(float64(kb)*ratio - 1e-9))
		}
		gone, all := 0, 0
		for p := 0; p < kb+m; p++ {
			if ch.Lost() {
				all++
				if p < kb {
					gone++
				}
			}
		}
		data, parity, lost = data+kb, parity+m, lost+all
		if all > m {
			missed += gone
		}
	}
	return
}

func simRS(frames []frame, ratio float64, ch loss) result {
	var r result
	missing := make([]int, len(frames))
	for i, f := range frames {
		d, p, m, _ := sendRS(f, ratio, ch)
		r.Data, r.Parity, missing[i] = r.Data+d, r.Parity+p, m
	}
	return r.count(missing)
}

// simSpan is Reed-Solomon over the packets of up to span frames in a row, a block closed early at limit data packets:
// a frame's parity is pooled with its neighbours', and a repair waits for the last frame of the block.
func simSpan(frames []frame, ratio float64, span, limit int, ch loss) result {
	var r result
	missing := make([]int, len(frames))
	var data []member // the data packets of the open block, as they went
	first := 0        // the first frame of the open block
	closeBlock := func() {
		if len(data) == 0 {
			return
		}
		m := 0
		if ratio > 0 {
			m = int(math.Ceil(float64(len(data))*ratio - 1e-9))
		}
		lost := 0
		for range m {
			if ch.Lost() {
				lost++
			}
		}
		for _, d := range data {
			if d.lost {
				lost++
			}
		}
		if lost > m {
			for _, d := range data {
				if d.lost {
					missing[d.frame]++
				}
			}
		}
		r.Data, r.Parity, data = r.Data+len(data), r.Parity+m, data[:0]
	}
	for i, f := range frames {
		if i-first >= span {
			closeBlock()
		}
		for range f.packets() {
			if len(data) == 0 {
				first = i
			}
			data = append(data, member{i, ch.Lost()})
			if len(data) >= limit {
				closeBlock()
			}
		}
	}
	closeBlock()
	return r.count(missing)
}

// adaptiveRatio picks the parity of the next second from the loss the viewer saw in the last one.
func adaptiveRatio(p float64) float64 {
	switch {
	case p < 0.002:
		return 0
	case p < 0.007:
		return 0.05
	case p < 0.015:
		return 0.10
	}
	return 0.20
}

// simAdaptive is simRS with the ratio following the measured loss, a second late.
func simAdaptive(frames []frame, fps int, ch loss) result {
	var r result
	missing := make([]int, len(frames))
	ratio, sent, lost := 0.0, 0, 0
	for i, f := range frames {
		if i%fps == 0 && sent > 0 {
			ratio, sent, lost = adaptiveRatio(float64(lost)/float64(sent)), 0, 0
		}
		d, p, m, l := sendRS(f, ratio, ch)
		r.Data, r.Parity, missing[i] = r.Data+d, r.Parity+p, m
		sent, lost = sent+d+p, lost+l
	}
	return r.count(missing)
}

// ---- GF(256), for the cost of encoding -----------------------------------------------------------------------------

var gfExp, gfLog = func() (exp [512]byte, log [256]int) {
	x := 1
	for i := 0; i < 255; i++ {
		exp[i], log[x] = byte(x), i
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		exp[i] = exp[i-255]
	}
	return
}()

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[gfLog[a]+gfLog[b]]
}

func gfInv(a byte) byte { return gfExp[255-gfLog[a]] }

var gfTables = func() (t [256][256]byte) {
	for c := range t {
		for i := range t[c] {
			t[c][i] = gfMul(byte(c), byte(i))
		}
	}
	return
}()

// mulAdd adds c·src into dst by a table of c: the inner step of a Reed-Solomon encoder without vector instructions.
func mulAdd(dst, src []byte, c byte) {
	t := &gfTables[c]
	for i, b := range src {
		dst[i] ^= t[b]
	}
}

// xorInto is the step of today's parity: a byte-by-byte XOR, as media/fec.go does it.
func xorInto(dst, src []byte) {
	for i, b := range src {
		dst[i] ^= b
	}
}

// ---- the table -----------------------------------------------------------------------------------------------------

func load(path string) (name string, fps int, frames []frame, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", 0, nil, err
	}
	var t struct {
		Name   string `json:"name"`
		Fps    int    `json:"fps"`
		Frames []struct {
			S int  `json:"s"`
			K bool `json:"k"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(b, &t); err != nil {
		return "", 0, nil, err
	}
	for _, f := range t.Frames {
		frames = append(frames, frame{f.S, f.K})
	}
	if t.Fps <= 0 || len(frames) == 0 {
		return "", 0, nil, fmt.Errorf("%s: no frames", path)
	}
	return t.Name, t.Fps, frames, nil
}

var channels = []struct {
	name string
	make func() loss
}{
	{"clean", func() loss { return iid(0, 1) }},
	{"iid 1%", func() loss { return iid(0.01, 1) }},
	{"iid 2%", func() loss { return iid(0.02, 1) }},
	{"iid 5%", func() loss { return iid(0.05, 1) }},
	{"GE 2% L1", func() loss { return gilbertAvg(0.02, 1, 1) }},
	{"GE 2% L3", func() loss { return gilbertAvg(0.02, 3, 1) }},
	{"GE 2% L8", func() loss { return gilbertAvg(0.02, 8, 1) }},
	// the stand's "burst" cell: netem gemodel 1% 25% 70% 0.1%
	{"stand burst", func() loss {
		return &gilbert{toBad: 0.01, toGood: 0.25, inBad: 0.7, inGood: 0.001, r: rand.New(rand.NewSource(1))}
	}},
}

func main() {
	minutes := flag.Int("minutes", 30, "minutes of video to send over every channel")
	flag.Parse()
	fmt.Println("trace | channel | scheme | broken frames % | broken/min | parity % of data packets")
	for _, path := range flag.Args() {
		name, fps, base, err := load(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		var frames []frame
		for len(frames) < *minutes*60*fps {
			frames = append(frames, base...)
		}
		frames = frames[:*minutes*60*fps]
		bytes, pk := 0, 0
		for _, f := range base {
			bytes, pk = bytes+f.Bytes, pk+f.packets()
		}
		fmt.Printf("# %s: %d fps, %.1f Mbit/s, %.1f packets a frame\n", name, fps,
			float64(bytes)*8*float64(fps)/float64(len(base))/1e6, float64(pk)/float64(len(base)))
		for _, c := range channels {
			for _, s := range []struct {
				name string
				run  func(loss) result
			}{
				{"none", func(l loss) result { return simRS(frames, 0, l) }},
				{"xor (today)", func(l loss) result { return simXOR(frames, fps, l) }},
				{"rs 5%", func(l loss) result { return simRS(frames, 0.05, l) }},
				{"rs 10%", func(l loss) result { return simRS(frames, 0.10, l) }},
				{"rs 20%", func(l loss) result { return simRS(frames, 0.20, l) }},
				{"rs adaptive", func(l loss) result { return simAdaptive(frames, fps, l) }},
				// one block a frame against one over several frames, within the product's 48 data packets and without it
				{"rs10 1 frame, 48", func(l loss) result { return simSpan(frames, 0.10, 1, 48, l) }},
				{"rs10 2 frames, 48", func(l loss) result { return simSpan(frames, 0.10, 2, 48, l) }},
				{"rs10 4 frames, 48", func(l loss) result { return simSpan(frames, 0.10, 4, 48, l) }},
				{"rs10 4 frames, 200", func(l loss) result { return simSpan(frames, 0.10, 4, rsBlock, l) }},
				{"rs20 1 frame, 48", func(l loss) result { return simSpan(frames, 0.20, 1, 48, l) }},
				{"rs20 2 frames, 48", func(l loss) result { return simSpan(frames, 0.20, 2, 48, l) }},
				{"rs20 4 frames, 48", func(l loss) result { return simSpan(frames, 0.20, 4, 48, l) }},
				{"rs20 4 frames, 200", func(l loss) result { return simSpan(frames, 0.20, 4, rsBlock, l) }},
			} {
				r := s.run(c.make())
				fmt.Printf("%s | %s | %s | %.3f | %.1f | %.1f\n", name, c.name, s.name,
					100*float64(r.Broken)/float64(r.Frames), float64(r.Broken)/float64(*minutes), 100*float64(r.Parity)/float64(r.Data))
			}
		}
	}
}
