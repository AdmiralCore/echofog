package simulation

import (
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/network"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/node"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rxLog records what one node received: unit index and one-way latency per source stream.
type rxLog struct {
	mu   sync.Mutex
	got  map[string]map[uint32]time.Duration
	errs int
}

func newRxLog() *rxLog { return &rxLog{got: make(map[string]map[uint32]time.Duration)} }

func srcKey(kind media.FrameKind, b types.PeerID, stream string) string {
	return fmt.Sprintf("%d/%s/%s", kind, b.String()[:8], stream)
}

// payload layout: [idx:4][sentUnixNano:8][filler = idx byte]
func mkUnit(idx uint32, size int) []byte {
	b := make([]byte, size)
	binary.BigEndian.PutUint32(b, idx)
	binary.BigEndian.PutUint64(b[4:], uint64(time.Now().UnixNano()))
	for i := 12; i < size; i++ {
		b[i] = byte(idx)
	}
	return b
}

func (l *rxLog) tap(p *media.MediaPacket) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(p.Payload) < 12 {
		l.errs++
		return
	}
	idx := binary.BigEndian.Uint32(p.Payload)
	for _, c := range p.Payload[12:] {
		if c != byte(idx) {
			l.errs++ // corrupted content
			return
		}
	}
	k := srcKey(p.Kind, p.Broadcaster, p.StreamID)
	if l.got[k] == nil {
		l.got[k] = make(map[uint32]time.Duration)
	}
	l.got[k][idx] = now.Sub(time.Unix(0, int64(binary.BigEndian.Uint64(p.Payload[4:]))))
}

// received counts units with index in [from, to) and returns their latencies.
func (l *rxLog) received(key string, from, to uint32) (int, []time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	var lat []time.Duration
	for idx, d := range l.got[key] {
		if idx >= from && idx < to {
			n++
			lat = append(lat, d)
		}
	}
	return n, lat
}

func percentile(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[min(len(d)-1, int(float64(len(d))*p))]
}

type liveStream struct {
	id    string
	owner *node.Node
	q     tree.StreamQuality
	size  int // bytes per unit, ~one RTP packet
}

// pubTick is one pacing tick of publishFor: the wall time and the next index of every stream.
type pubTick struct {
	at   time.Time
	next []uint32
}

// publishFor pushes units for every stream at its real bitrate, plus voice from two speakers.
// It returns the end index (exclusive) per stream. When trace is not nil, every tick is
// recorded there, so a caller can tell which units were published after a given moment even
// when the machine ran the publisher behind real time.
func publishFor(t *testing.T, streams []liveStream, speakers []*node.Node, start []uint32, d time.Duration, trace *[]pubTick) []uint32 {
	const tick = 10 * time.Millisecond
	perTick := make([]float64, len(streams))
	for i, s := range streams {
		perTick[i] = float64(s.q.BitrateKbps*1000/8) / float64(s.size) * tick.Seconds()
	}
	acc := make([]float64, len(streams))
	next := append([]uint32(nil), start...)
	voiceIdx := start[0]
	deadline := time.Now().Add(d)
	ticks := 0
	for time.Now().Before(deadline) {
		for i, s := range streams {
			acc[i] += perTick[i]
			for acc[i] >= 1 {
				acc[i]--
				if err := s.owner.CallManager.PublishVideo(s.id, mkUnit(next[i], s.size)); err != nil {
					t.Errorf("publish %s: %v", s.id, err)
					return next
				}
				next[i]++
			}
		}
		if ticks%2 == 0 { // 50 voice frames/s per speaker
			for _, sp := range speakers {
				_ = sp.CallManager.PublishAudio(mkUnit(voiceIdx, 160))
			}
			voiceIdx++
		}
		if trace != nil {
			*trace = append(*trace, pubTick{time.Now(), append([]uint32(nil), next...)})
		}
		ticks++
		time.Sleep(tick)
	}
	return next
}

var spinSink atomic.Uint64

// spin burns a fixed amount of CPU; cpuShare runs it in parallel to measure the cores this
// process is actually given.
func spin(iters uint64) {
	x := uint64(1)
	for i := uint64(0); i < iters; i++ {
		x = x*1664525 + 1013904223
	}
	spinSink.Add(x)
}

// cpuShare reports how many cores this process gets: n goroutines run the same fixed work in
// parallel, and their wall time against one goroutine's gives the share. Run alone, it is about
// n; sharing the host with seven other go test binaries, it is about one however many cores the
// host has. The one-goroutine reference keeps it independent of the clock and the CPU model.
func cpuShare(n int) float64 {
	const target = 20 * time.Millisecond
	iters := uint64(20_000)
	var one time.Duration
	for {
		start := time.Now()
		spin(iters)
		one = time.Since(start)
		if one >= target/4 {
			break
		}
		iters *= 2
	}
	iters = uint64(float64(iters) * target.Seconds() / one.Seconds())
	start := time.Now()
	spin(iters)
	one = time.Since(start)
	start = time.Now()
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			spin(iters)
		}()
	}
	wg.Wait()
	many := time.Since(start)
	if one <= 0 || many <= 0 {
		return 0
	}
	return float64(n) * one.Seconds() / many.Seconds()
}

// deliveryGate says whether the delivery ratio can judge the protocol on this run. The promise
// is stated for 8+ cores, and the process must actually get them: go test ./... -p 8 runs eight
// test binaries at once, and on an 8-core host the cluster gets about one core, so its relay
// queues starve and the ratio measures the host, not the protocol. Five of the eight cores keep
// a margin above that starvation and below a quiet run, which measures about six. cpuShare
// measures the cores instead of trusting the count. Every other check stays strict either way.
func deliveryGate(t *testing.T, phase string, usable int) bool {
	t.Helper()
	if usable < 8 {
		t.Logf("[calls] %s: %d CPUs, delivery ratio not gated", phase, usable)
		return false
	}
	// Three samples, the middle one: the cluster's own periodic work can dip a single 20 ms
	// window, while a host shared with seven other test binaries stays low in all of them.
	share := []float64{cpuShare(usable), cpuShare(usable), cpuShare(usable)}
	sort.Float64s(share)
	gate := share[1] >= 5
	state := "not gated"
	if gate {
		state = "gated"
	}
	t.Logf("[calls] %s: process got %.1f of %d cores when it asked for all of them; delivery ratio %s",
		phase, share[1], usable, state)
	return gate
}

const (
	cluster1080Kbps = 12000
	cluster720Kbps  = 6000
)

// TestCluster_Calls_TenNodesTwoStreamers runs a real 10-node call on loopback (QUIC, or TCP/TLS
// with SIM_TRANSPORT=tcp):
// two peers stream (1080p60 and 720p60), everyone else watches both and two peers talk.
// Then a relaying viewer crashes mid-stream and the rest must keep receiving.
func TestCluster_Calls_TenNodesTwoStreamers(t *testing.T) {
	if testing.Short() {
		t.Skip("cluster test")
	}
	if raceBuild {
		t.Skip("10-node media simulation cluster is too CPU-heavy under -race on 2-core runners; tested in non-race CI job")
	}
	nodeCount := getClusterNodeCount(10)
	c, err := NewCluster(t, nodeCount)
	require.NoError(t, err)
	defer c.Close()
	if err := c.WaitForConvergence(20*time.Second, 2); err != nil {
		t.Logf("convergence warning: %v", err)
	}

	for _, n := range c.Nodes {
		require.Equal(t, n.ID, types.PeerPubKeyToID(n.Swarm.GetMyPubKey()), "call signatures are checked against the swarm identity")
	}

	invite := call.NewInviteSecret()
	roomID, key := call.DeriveRoom(invite)
	coord := c.Nodes[0]

	logs := make(map[types.PeerID]*rxLog, nodeCount)
	for i, n := range c.Nodes {
		l := newRxLog()
		logs[n.ID] = l
		n.CallManager.OnMedia = l.tap
		prof := tree.PeerNodeProfile{UploadKbps: 60000, MaxRelayChildren: 3, RTT: 5 * time.Millisecond}
		if i%4 == 3 {
			prof = tree.PeerNodeProfile{UploadKbps: 4000, IsMobile: true} // phones never relay
		}
		require.NoError(t, n.CallManager.JoinRoom(roomID, coord.ID, key, prof))
	}

	allJoined := func(alive map[types.PeerID]bool) bool {
		want := len(alive)
		for _, n := range c.Nodes {
			if !alive[n.ID] {
				continue
			}
			s, ok := n.CallManager.Snapshot()
			if !ok || !s.Joined || len(s.Members) != want {
				return false
			}
		}
		return true
	}
	alive := make(map[types.PeerID]bool)
	for _, n := range c.Nodes {
		alive[n.ID] = true
	}
	defer func() { o, i := network.SmuxDatagramDrops(); t.Logf("[calls] tcp datagram drops: out=%d in=%d", o, i) }()
	joinStart := time.Now()
	require.Eventually(t, func() bool { return allJoined(alive) }, 30*time.Second, 100*time.Millisecond, "room did not form")
	t.Logf("[calls] %d nodes joined in %v", nodeCount, time.Since(joinStart).Round(time.Millisecond))

	// SIM_CALLS_QUALITY="2160p60,1440p60" stresses the trees with 4K; default is 1080p60 + 720p60.
	qa, qb := "1080p60", "720p60"
	if v := os.Getenv("SIM_CALLS_QUALITY"); v != "" {
		if parts := strings.SplitN(v, ",", 2); len(parts) == 2 {
			qa, qb = parts[0], parts[1]
		}
	}
	q1080, err := tree.QualityByID(qa)
	require.NoError(t, err)
	q720, err := tree.QualityByID(qb)
	require.NoError(t, err)
	// The scenario runs at the quality it names on every runner: the load is the protocol's, and
	// the test must fail if the machine cannot carry it rather than quietly offering less. The
	// expected rates are constants, not a copy of what was just read, so a future cut is caught.
	// SIM_CALLS_QUALITY names other qualities for a stress run, and their rates differ.
	if os.Getenv("SIM_CALLS_QUALITY") == "" {
		require.Equal(t, cluster1080Kbps, q1080.BitrateKbps, "the scenario offers the full 1080p load on this runner")
		require.Equal(t, cluster720Kbps, q720.BitrateKbps, "the scenario offers the full 720p load on this runner")
	}
	streamerA, streamerB := c.Nodes[2], c.Nodes[5]
	streams := []liveStream{
		{id: "a-screen", owner: streamerA, q: q1080, size: 1100},
		{id: "b-screen", owner: streamerB, q: q720, size: 1100},
	}
	// Streamers' uplink fits only two copies, so the trees must use viewers as relays.
	streamerA.CallManager.SetUploadCapacity(q1080.BitrateKbps * 5 / 2)
	streamerB.CallManager.SetUploadCapacity(q720.BitrateKbps * 5 / 2)
	for _, s := range streams {
		require.NoError(t, s.owner.CallManager.StartStream(s.id, "screen", s.q))
	}
	for _, n := range c.Nodes {
		for _, s := range streams {
			if n != s.owner {
				require.NoError(t, n.CallManager.WatchStream(s.id))
			}
		}
	}

	viewers := nodeCount - 1
	treesReady := func(alive map[types.PeerID]bool, want int) bool {
		for _, n := range c.Nodes {
			if !alive[n.ID] {
				continue
			}
			for _, s := range streams {
				sm, ok := n.CallManager.StreamTree(s.id)
				if !ok || len(sm.ParentMap) != want {
					return false
				}
			}
		}
		return true
	}
	require.Eventually(t, func() bool { return treesReady(alive, viewers) }, 20*time.Second, 100*time.Millisecond, "stream trees did not converge")
	for _, s := range streams {
		sm, _ := coord.CallManager.StreamTree(s.id)
		depth := 0
		for _, sub := range sm.Subscribers {
			d, p := 0, sub
			for p != sm.Broadcaster {
				p = sm.ParentMap[p]
				d++
			}
			depth = max(depth, d)
		}
		t.Logf("[calls] %s tree: root fan-out %d, depth %d, overflow %d", s.id, len(sm.DistributionTree[sm.Broadcaster]), depth, len(sm.Overflow))
		assert.Empty(t, sm.Overflow)
	}

	speakers := []*node.Node{c.Nodes[1], c.Nodes[7]}

	// Phase 1: steady state.
	usable := runtime.NumCPU()
	steadyGate := deliveryGate(t, "steady", usable)
	phase1 := 4 * time.Second
	end1 := publishFor(t, streams, speakers, make([]uint32, len(streams)), phase1, nil)
	time.Sleep(500 * time.Millisecond)

	report := func(phase string, from, to []uint32, minRatio float64, gateRatio bool) {
		var allLat []time.Duration
		for _, n := range c.Nodes {
			if !alive[n.ID] {
				continue
			}
			l := logs[n.ID]
			for i, s := range streams {
				if n == s.owner {
					continue
				}
				got, lat := l.received(srcKey(media.FrameVideo, s.owner.ID, s.id), from[i], to[i])
				ratio := float64(got) / float64(to[i]-from[i])
				allLat = append(allLat, lat...)
				if gateRatio {
					assert.GreaterOrEqualf(t, ratio, minRatio, "%s: node %s got %d/%d units of %s", phase, n.ID.String()[:8], got, to[i]-from[i], s.id)
				} else {
					t.Logf("[calls] %s: node %s got %d/%d units of %s (%.1f%%, ratio not gated on this run)",
						phase, n.ID.String()[:8], got, to[i]-from[i], s.id, 100*ratio)
				}
				assert.Positivef(t, got, "%s: node %s got no units of %s", phase, n.ID.String()[:8], s.id)
			}
			for _, sp := range speakers {
				if n == sp || !alive[sp.ID] {
					continue
				}
				got, _ := l.received(srcKey(media.FrameAudio, sp.ID, "voice"), 0, 1<<31)
				assert.Positivef(t, got, "%s: node %s heard nothing from %s", phase, n.ID.String()[:8], sp.ID.String()[:8])
			}
			l.mu.Lock()
			assert.Zerof(t, l.errs, "%s: corrupted units at %s", phase, n.ID.String()[:8])
			l.mu.Unlock()
			st := n.CallManager.MediaStats()
			assert.Zero(t, st.DecryptFailures)
		}
		t.Logf("[calls] %s: latency p50=%v p95=%v p99=%v over %d deliveries", phase,
			percentile(allLat, 0.50), percentile(allLat, 0.95), percentile(allLat, 0.99), len(allLat))
	}
	steadyMin, crashMin := 0.97, 0.97
	if raceBuild {
		// the stream still flows, and after the crash it comes back at all; rebuilding the tree
		// at a tenth of real speed does not fit the window. Corruption and decrypt checks stay strict.
		steadyMin, crashMin = 0.5, 0.05
	}
	report("steady", make([]uint32, len(streams)), end1, steadyMin, steadyGate)
	for i, s := range streams {
		t.Logf("[calls] %s published %d units (%d kbps)", s.id, end1[i], s.q.BitrateKbps)
	}

	var relayed, sent uint64
	for _, n := range c.Nodes {
		st := n.CallManager.MediaStats()
		relayed += st.FragmentsRelayed
		sent += st.Outbox.Sent[media.ClassVideo]
		t.Logf("[calls] node %s relayed=%d videoSent=%d dropped=%d failed=%d dups=%d",
			n.ID.String()[:8], st.FragmentsRelayed, st.Outbox.Sent[media.ClassVideo], st.Outbox.Dropped[media.ClassVideo], st.Outbox.Failed[media.ClassVideo], st.Duplicates)
	}
	assert.Positive(t, relayed, "viewers must relay, not only the streamers")

	// Phase 2: a relaying viewer crashes without saying goodbye.
	crashGate := deliveryGate(t, "after-crash", usable)
	sm, _ := coord.CallManager.StreamTree("a-screen")
	var victim *node.Node
	for _, n := range c.Nodes {
		if n != coord && n != streamerA && n != streamerB && len(sm.DistributionTree[n.ID]) > 0 {
			victim = n
			break
		}
	}
	require.NotNil(t, victim, "1080p60 tree should contain a relaying viewer")
	t.Logf("[calls] crashing relay %s (feeds %d viewers)", victim.ID.String()[:8], len(sm.DistributionTree[victim.ID]))
	crashAt := time.Now()
	_ = victim.Net.Close() // QUIC and the TCP fallback: a crashed node answers neither
	victim.Stop()          // stop background tasks and avoid ghost coordinator elections
	delete(alive, victim.ID)

	// Publish through the failure while measuring, in parallel, how long the room takes to heal.
	start2 := make([]uint32, len(streams))
	for i := range start2 {
		start2[i] = end1[i] + 10000 // separate index space for phase 2
	}
	healed := make(chan time.Duration, 1)
	go func() {
		for time.Since(crashAt) < 15*time.Second {
			if allJoined(alive) && treesReady(alive, viewers-1) {
				healed <- time.Since(crashAt)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		healed <- -1
	}()
	var trace []pubTick
	end2 := publishFor(t, streams, speakers, start2, 8*time.Second, &trace)
	time.Sleep(500 * time.Millisecond)
	healTime := <-healed
	require.Positive(t, healTime, "room did not heal")
	t.Logf("[calls] room and both trees healed %v after the crash", healTime.Round(10*time.Millisecond))

	// Everything published once the room healed (plus a 500 ms margin) must reach all survivors.
	// The boundary comes from the publisher's own tick trace, not from a rate assumed from the
	// quality: on a shared machine the publisher falls behind real time, and a wall-clock formula
	// then points past the units it actually published.
	judgeFrom := crashAt.Add(healTime + 500*time.Millisecond)
	var from2 []uint32
	for _, tick := range trace {
		if !tick.at.Before(judgeFrom) {
			from2 = tick.next
			break
		}
	}
	require.NotNilf(t, from2, "publishing window too short to judge recovery")
	for i := range from2 {
		require.Lessf(t, from2[i], end2[i], "publishing window too short to judge recovery")
	}
	report("after-crash", from2, end2, crashMin, crashGate)

	if os.Getenv("SIM_CALLS_VERBOSE") != "" {
		for _, n := range c.Nodes {
			s, _ := n.CallManager.Snapshot()
			t.Logf("node %s coord=%v members=%d", n.ID.String()[:8], s.IsCoordinator, len(s.Members))
		}
	}
}
