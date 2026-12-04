package call

import (
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// One viewer on a direct path gets one layer; anything more gets all of them at once, and one layer
// again only after oneLayerBackAfter of a single viewer (E30-LAYERS-1V1-1).
func TestOneViewerRule(t *testing.T) {
	at := func(s float64) time.Time { return time.Unix(1000, 0).Add(time.Duration(s * float64(time.Second))) }
	var r oneViewerRule
	assert.False(t, r.step(false, false, at(0)), "nobody watches: all layers")
	assert.True(t, r.step(true, false, at(1)), "the first single viewer: one layer at once")
	assert.True(t, r.step(false, false, at(2)), "the viewer left: nothing to change")
	assert.True(t, r.step(true, false, at(3)), "and came back: still one")

	assert.False(t, r.step(false, true, at(4)), "a second viewer or a relay: all layers at once")
	assert.False(t, r.step(true, false, at(5)), "alone again: not yet")
	assert.False(t, r.step(true, false, at(34.9)))
	assert.True(t, r.step(true, false, at(35)), "after 30 s alone: one layer")

	// a second viewer that comes and goes every 5 s never lets the stream fall back to one layer
	assert.False(t, r.step(false, true, at(40)))
	for s := 40.0; s < 200; s += 5 {
		assert.False(t, r.step(true, false, at(s+0.1)), "at %v s", s)
		assert.False(t, r.step(true, false, at(s+4.9)), "at %v s", s)
		assert.False(t, r.step(false, true, at(s+5)), "at %v s", s)
	}

	// time with nobody watching does not count towards the 30 s
	assert.False(t, r.step(true, false, at(300)))
	assert.False(t, r.step(true, false, at(320)))
	assert.False(t, r.step(false, false, at(321)))
	assert.False(t, r.step(true, false, at(340)))
	assert.False(t, r.step(true, false, at(369)))
	assert.True(t, r.step(true, false, at(370)))
}

func TestWatchersOf(t *testing.T) {
	self, a, b := types.PeerID{1}, types.PeerID{2}, types.PeerID{3}
	direct := func(types.PeerID) bool { return false }
	relayed := func(p types.PeerID) bool { return p == a }
	for _, c := range []struct {
		name           string
		subs, children []types.PeerID
		relayed        func(types.PeerID) bool
		single, crowd  bool
	}{
		{"nobody", nil, nil, direct, false, false},
		{"only ourselves", []types.PeerID{self}, nil, direct, false, false},
		{"one viewer fed by us", []types.PeerID{a}, []types.PeerID{a}, direct, true, false},
		{"ourselves do not count", []types.PeerID{self, a}, []types.PeerID{a}, direct, true, false},
		{"one viewer behind a relay circuit", []types.PeerID{a}, []types.PeerID{a}, relayed, false, true},
		{"one viewer not fed by us", []types.PeerID{a}, nil, direct, false, true},
		{"one viewer, another node feeds it", []types.PeerID{a}, []types.PeerID{b}, direct, false, true},
		{"two viewers", []types.PeerID{a, b}, []types.PeerID{a, b}, direct, false, true},
		{"two viewers in a chain", []types.PeerID{a, b}, []types.PeerID{a}, direct, false, true},
	} {
		single, crowd := watchersOf(c.subs, c.children, self, c.relayed)
		assert.Equal(t, c.single, single, "%s: single", c.name)
		assert.Equal(t, c.crowd, crowd, "%s: crowd", c.name)
	}
}

// layeredFake is an encoder whose layers the call may set; it keeps what it was asked, in order.
type layeredFake struct {
	mu    sync.Mutex
	calls []string
}

func (f *layeredFake) note(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *layeredFake) SetBitrate(uint64)       {}
func (f *layeredFake) RequestKeyframe()        { f.note("keyframe") }
func (f *layeredFake) SetTemporalLayers(n int) { f.note("layers " + strconv.Itoa(n)) }

func (f *layeredFake) since(i int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls[min(i, len(f.calls)):])
}

func (f *layeredFake) layers() []string {
	var out []string
	for _, c := range f.since(0) {
		if c != "keyframe" {
			out = append(out, c)
		}
	}
	return out
}

func TestRoom_OneViewerGetsOneLayer(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	b := nodes[1]
	enc := &layeredFake{}
	b.cm.mu.Lock()
	b.cm.adaptiveLayers = true
	b.cm.mu.Unlock()
	b.cm.SetLocalEncoder(bridge.RoleScreen, enc)
	q, _ := tree.QualityByID("720p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	require.NoError(t, nodes[0].cm.WatchStream("s"))
	require.Eventually(t, func() bool { return slices.Equal(enc.layers(), []string{"layers 1"}) },
		5*time.Second, 20*time.Millisecond, "one viewer: one layer")

	mark := len(enc.since(0))
	require.NoError(t, nodes[2].cm.WatchStream("s"))
	// Key pictures asked for before the second viewer is known here may come before the layers, so
	// only what follows them is looked at; that none the newcomer asks for comes before them is held
	// by TestRoom_LayersReachTheEncoderBeforeTheKeyPicture.
	require.Eventually(t, func() bool { return slices.Contains(enc.since(mark), "layers 0") },
		testutil.Slow(5*time.Second), 20*time.Millisecond, "second viewer: all layers")
	mark = len(enc.since(0))
	// The newcomer's first request may reach us before we know it is our child, and be dropped; with
	// no media from this encoder nothing would make it ask again, so the test does.
	if !assert.Eventually(t, func() bool {
		nodes[2].cm.RequestKeyframe("s")
		return slices.Contains(enc.since(mark), "keyframe")
	}, testutil.Slow(5*time.Second), 20*time.Millisecond) {
		t.Fatalf("second viewer: no key picture after all layers; the encoder got %v", enc.since(0))
	}

	require.NoError(t, nodes[2].cm.UnwatchStream("s"))
	time.Sleep(2 * rateInterval)
	assert.Equal(t, []string{"layers 1", "layers 0"}, enc.layers(), "alone again for 2 s: still all layers")
}

// The calls to the encoder run after the manager's lock is released, so two of them may run in the
// other order: what the encoder keeps must still be the latest decision.
func TestOneViewerTellsTheLatest(t *testing.T) {
	enc := &layeredFake{}
	s := &oneViewerState{enc: enc}
	one := s.tell(1)
	all := s.tell(0)
	all()
	one()
	if got := enc.layers(); len(got) > 0 { // none: it still codes all its layers
		assert.Equal(t, "layers 0", got[len(got)-1], "%v", got)
	}
}

// oneViewerRoom is a room whose second node broadcasts to one viewer, its encoder already told to
// code one layer.
func oneViewerRoom(t *testing.T) ([]*testNode, *layeredFake) {
	t.Helper()
	nodes, _ := newRoom(t, newMesh(), 3)
	b := nodes[1]
	enc := &layeredFake{}
	b.cm.mu.Lock()
	b.cm.adaptiveLayers = true
	b.cm.mu.Unlock()
	b.cm.SetLocalEncoder(bridge.RoleScreen, enc)
	q, _ := tree.QualityByID("720p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	require.NoError(t, nodes[0].cm.WatchStream("s"))
	require.Eventually(t, func() bool { return slices.Equal(enc.layers(), []string{"layers 1"}) },
		5*time.Second, 20*time.Millisecond, "one viewer: one layer")
	return nodes, enc
}

// The decision for all layers is taken, but its call to the encoder still waits its turn when a key
// picture is served from another goroutine: the layers must reach the encoder first all the same.
func TestRoom_LayersReachTheEncoderBeforeTheKeyPicture(t *testing.T) {
	nodes, enc := oneViewerRoom(t)
	cm := nodes[1].cm
	cm.mu.Lock()
	room := cm.activeRoom
	s := room.oneViewer["s"]
	if s == nil {
		cm.mu.Unlock()
		t.Fatal("no layers state for the stream")
	}
	s.rule, s.one = oneViewerRule{held: true}, false // as after a second viewer
	late := s.tell(0)
	mark := len(enc.since(0))
	cm.serveKeyframeLocked(room, "s", bridge.RoleScreen, cm.now(), keyframeForViewer)
	cm.unlockAndFlush()

	got := enc.since(mark)
	require.Contains(t, got, "layers 0", "%v", got)
	require.Contains(t, got, "keyframe", "%v", got)
	assert.Less(t, slices.Index(got, "layers 0"), slices.Index(got, "keyframe"), "%v", got)
	late()
	assert.Equal(t, []string{"layers 1", "layers 0"}, enc.layers(), "the waiting call has nothing left to say")
}

// An encoder that takes the place of another starts with all its layers and is told again.
func TestRoom_ANewEncoderIsToldItsLayers(t *testing.T) {
	nodes, _ := oneViewerRoom(t)
	next := &layeredFake{}
	nodes[1].cm.SetLocalEncoder(bridge.RoleScreen, next)
	require.Eventually(t, func() bool { return slices.Equal(next.layers(), []string{"layers 1"}) },
		5*time.Second, 20*time.Millisecond, "the new encoder is told one layer")
}

// Without the switch the call leaves the encoder's layers alone.
func TestRoom_AdaptiveLayersOffByDefault(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	b := nodes[1]
	enc := &layeredFake{}
	b.cm.SetLocalEncoder(bridge.RoleScreen, enc)
	q, _ := tree.QualityByID("720p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	require.NoError(t, nodes[0].cm.WatchStream("s"))
	require.Eventually(t, func() bool { return slices.Contains(enc.since(0), "keyframe") }, 5*time.Second, 20*time.Millisecond)
	time.Sleep(2 * rateInterval)
	assert.Empty(t, enc.layers())
}

func TestAdaptiveLayersSwitch(t *testing.T) {
	for env, want := range map[string]bool{"": false, "0": false, "1": true} {
		t.Setenv(adaptiveLayersSwitch, env)
		assert.Equal(t, want, newCallManager(nil, nil, types.PeerID{1}).adaptiveLayers, "%q", env)
	}
}
