package relay

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/carrier/quicx"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// The load of an anchor with thousands of circuits, measured by hand:
//
//	ECHOFOG_ANCHOR_SCALE=500,1000,2048 go test -run AnchorScale$ -v -timeout 30m ./internal/v2/relay/
//
// The anchor is a process of its own (this test binary), on one processor when taskset is there,
// and its nodes are in the test process; between them are noise3 flows over the loopback.

const (
	scaleEnv      = "ECHOFOG_ANCHOR_SCALE"
	scaleChildEnv = "ECHOFOG_ANCHOR_SCALE_CHILD"
	scalePacket   = 1200
	scalePerReq   = 250 // circuits of one requester: a QUIC connection takes 256 streams
	scaleMark     = "anchor-scale "
)

type scaleHello struct {
	Port int
	Mask string
	Card []byte
}

type scaleStat struct {
	Heap, Stacks, Sys, RSS, Peak uint64 // bytes; Heap is what lives after a collection
	Goroutines                   int
	CPU                          time.Duration
	Circuits                     int
}

func procStatus(key string) uint64 {
	b, _ := os.ReadFile("/proc/self/status")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == key+":" {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			return n << 10
		}
	}
	return 0
}

func procCPU() time.Duration {
	b, _ := os.ReadFile("/proc/self/stat")
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	if len(f) < 13 {
		return 0
	}
	u, _ := strconv.ParseUint(f[11], 10, 64)
	k, _ := strconv.ParseUint(f[12], 10, 64)
	return time.Duration(u+k) * 10 * time.Millisecond
}

// TestAnchorScaleChild is the anchor process of TestAnchorScale.
func TestAnchorScaleChild(t *testing.T) {
	if os.Getenv(scaleChildEnv) == "" {
		t.Skip("the anchor of TestAnchorScale")
	}
	var lim Limits
	lim.PerSession, lim.Total, lim.PerIP = 256, 2048, 1<<20 // all nodes are on the loopback
	lim.RateBytes, lim.PerPeerDay, lim.PerCircuit = 1<<40, 1<<60, 1<<60
	w := newWorld(t, ServerConfig{Limits: lim})
	w.ctx = context.Background()
	var sk [32]byte
	_, _ = rand.Read(sk[:])
	pub, err := curve25519.X25519(sk[:], curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	cfg := noise3.ListenerConfig{
		Keys: []noise3.MaskKey{{Private: sk, NotAfter: time.Now().Add(time.Hour)}}, MaxPendingPerIP: 4096}
	// The anchor's streams have the window of a server that relays; ECHOFOG_ANCHOR_SCALE_WINDOW (KiB)
	// tries another one, 0 the default of QUIC.
	cfg.StreamWindow = quicx.RelayStreamWindow
	if k, err := strconv.ParseUint(os.Getenv(scaleEnv+"_WINDOW"), 10, 32); err == nil {
		cfg.StreamWindow = k << 10
	}
	l, err := noise3.Listen("127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, card := w.r.own()
	hello, _ := json.Marshal(scaleHello{Port: l.Addr().(*net.UDPAddr).Port, Mask: hex.EncodeToString(pub), Card: card})
	fmt.Printf("%s%s\n", scaleMark, hello)
	go func() {
		for {
			c, err := l.Accept(w.ctx)
			if err != nil {
				return
			}
			go func() {
				est, err := session.Accept(w.ctx, &oneListener{c: c}, session.AcceptConfig{Local: w.r.local(true)})
				if err != nil {
					fmt.Println("accept:", err)
					return
				}
				s := &side{w: w, rEst: est, node: est.Peer.NodeID, listed: true, addr: netip.MustParseAddrPort("127.0.0.1:4000")}
				w.mu.Lock()
				w.nodes[s.node] = s
				w.mu.Unlock()
				for {
					st, err := est.Session.AcceptStream(w.ctx)
					if err != nil {
						return
					}
					go w.srv.Handle(w.ctx, w.peerOf(s), st)
				}
			}()
		}
	}()
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() && in.Text() == "stat" {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		b, _ := json.Marshal(scaleStat{Heap: m.HeapAlloc, Stacks: m.StackInuse, Sys: m.Sys - m.HeapReleased,
			RSS: procStatus("VmRSS"), Peak: procStatus("VmHWM"), Goroutines: runtime.NumGoroutine(), CPU: procCPU(),
			Circuits: w.srv.ActiveCircuits()})
		fmt.Printf("%s%s\n", scaleMark, b)
	}
	os.Exit(0)
}

type anchorProc struct {
	t     *testing.T
	in    io.Writer
	lines chan string
}

func startAnchor(t *testing.T) (*anchorProc, scaleHello) {
	t.Helper()
	args := []string{os.Args[0], "-test.run=^TestAnchorScaleChild$", "-test.v", "-test.timeout=20m"}
	if _, err := exec.LookPath("taskset"); err == nil {
		args = append([]string{"taskset", "-c", "0"}, args...)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), scaleChildEnv+"=1", "GOMAXPROCS=1")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	a := &anchorProc{t: t, in: in, lines: make(chan string, 16)}
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			if s, ok := strings.CutPrefix(sc.Text(), scaleMark); ok {
				a.lines <- s
			}
		}
		close(a.lines)
	}()
	var h scaleHello
	a.read(&h)
	return a, h
}

func (a *anchorProc) read(v any) {
	a.t.Helper()
	select {
	case s, ok := <-a.lines:
		if !ok {
			a.t.Fatal("the anchor ended")
		}
		if err := json.Unmarshal([]byte(s), v); err != nil {
			a.t.Fatal(err)
		}
	case <-time.After(time.Minute):
		a.t.Fatal("the anchor does not answer")
	}
}

func (a *anchorProc) stat() scaleStat {
	a.t.Helper()
	fmt.Fprintln(a.in, "stat")
	var s scaleStat
	a.read(&s)
	return s
}

type scaleNode struct {
	node [32]byte
	est  *session.Established
	hub  *Hub
}

type scaleCircuit struct {
	a, b   *Circuit
	paused atomic.Bool
	out    chan int // packets to write at A
}

type latencies struct {
	mu   sync.Mutex
	all  []time.Duration
	recv atomic.Uint64
}

func (l *latencies) take() []time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.all
	l.all = nil
	slices.Sort(out)
	return out
}

func TestAnchorScale(t *testing.T) {
	spec := os.Getenv(scaleEnv)
	if spec == "" {
		t.Skip("set " + scaleEnv + "=500,1000,2048")
	}
	for _, s := range strings.Split(spec, ",") {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(s, func(t *testing.T) { scaleRun(t, n, 0) })
	}
}

// unreadHeapLimit is the heap an anchor may reach with 2048 circuits nobody reads, written to both
// ways: 4096 windows of relay streams and what the circuits themselves take.
const unreadHeapLimit = 400 << 20

// 2048 circuits nobody reads cost the anchor their windows and no more, however few sessions they
// come from: past its window a circuit holds its sender back. A minute of load, run by hand like the
// measurement.
func TestUnreadCircuitsStayAtTheirWindows(t *testing.T) {
	if os.Getenv(scaleEnv) == "" {
		t.Skip("run by hand: " + scaleEnv + "=1 -run UnreadCircuits")
	}
	t.Setenv(scaleEnv+"_STALL", "1")
	scaleRun(t, 2048, unreadHeapLimit)
}

// scaleRun opens n circuits through an anchor of its own and loads it; with heapLimit the heap of the
// anchor may not pass it while nobody reads.
func scaleRun(t *testing.T, n int, heapLimit uint64) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	anchor, hello := startAnchor(t)
	rCard, err := objects.VerifyCard(hello.Card, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mask, err := hex.DecodeString(hello.Mask)
	if err != nil {
		t.Fatal(err)
	}
	maskKey := [32]byte(mask)
	connect := func() *scaleNode {
		node := newTNode(t)
		dctx, done := context.WithTimeout(ctx, 30*time.Second)
		defer done()
		c, err := noise3.NewDialer(noise3.DialerConfig{MaskKey: &maskKey}).Dial(dctx, carrier.DialRequest{
			Addr: &pb.Addr{Suite: objects.SuiteNoise3, Host: "127.0.0.1", Port: uint32(hello.Port)}})
		if err != nil {
			t.Fatalf("dial the anchor: %v", err)
		}
		est, err := session.Dial(dctx, rCard, carrier.Attempt{Kind: carrier.AttemptCarrier}, node.local(false), session.WithCarrier(c))
		if err != nil {
			t.Fatalf("session with the anchor: %v", err)
		}
		t.Cleanup(func() { _ = est.Session.Close() })
		_, own := node.own()
		card, err := objects.VerifyCard(own, node.now)
		if err != nil {
			t.Fatal(err)
		}
		return &scaleNode{node: card.NodeID, est: est, hub: NewHub()}
	}
	nReq := (n + scalePerReq - 1) / scalePerReq
	nTgt := ((n+nReq-1)/nReq + 1) / 2 // two circuits a pair
	// ECHOFOG_ANCHOR_SCALE_SESSIONS spreads the circuits over that many sessions, half of each side.
	if s, err := strconv.Atoi(os.Getenv(scaleEnv + "_SESSIONS")); err == nil && s >= 2*nReq {
		nReq, nTgt = s/2, s/2
	}
	var reqs, tgts []*scaleNode
	for range nReq {
		reqs = append(reqs, connect())
	}
	for range nTgt {
		tgts = append(tgts, connect())
	}
	rNode := reqs[0].est.Peer.NodeID
	var inbound sync.Map // circuit id -> chan *Circuit
	slot := func(cid uint64) chan *Circuit {
		c, _ := inbound.LoadOrStore(cid, make(chan *Circuit, 1))
		return c.(chan *Circuit)
	}
	for _, b := range tgts {
		go func() {
			for {
				st, err := b.est.Session.AcceptStream(ctx)
				if err != nil {
					return
				}
				go func() {
					in, err := Answer(st, rNode, b.hub, nil, func(Incoming) bool { return true })
					if err == nil {
						slot(in.Incoming.CID) <- in.Stream
					}
				}()
			}
		}()
	}
	time.Sleep(5 * time.Second)
	base := anchor.stat()

	circuits := make([]*scaleCircuit, n)
	var wg sync.WaitGroup
	gate := make(chan struct{}, 32)
	began := time.Now()
	for i := range n {
		wg.Add(1)
		gate <- struct{}{}
		go func() {
			defer func() { <-gate; wg.Done() }()
			a, b := reqs[i%nReq], tgts[(i/nReq)%nTgt]
			if nReq == nTgt { // no pair gets more than its two circuits
				b = tgts[(i+i/nReq)%nTgt]
			}
			dctx, done := context.WithTimeout(ctx, 30*time.Second)
			defer done()
			circ, err := Dial(dctx, func(c context.Context) (*mux.Stream, error) { return a.est.Session.OpenStream(c, 5, 2) }, rNode, b.node, ConnectOptions{})
			if err != nil {
				t.Errorf("circuit %d: %v", i, err)
				return
			}
			select {
			case far := <-slot(circ.CID()):
				circuits[i] = &scaleCircuit{a: circ, b: far, out: make(chan int, 64)}
			case <-dctx.Done():
				t.Errorf("circuit %d: no INCOMING", i)
			}
		}()
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	opening := time.Since(began)
	lat := &latencies{}
	for _, c := range circuits {
		go func() { // the far end reads
			buf := make([]byte, scalePacket)
			for {
				for c.paused.Load() {
					time.Sleep(100 * time.Millisecond)
				}
				if _, err := io.ReadFull(c.b.pipe, buf); err != nil {
					return
				}
				d := time.Duration(time.Now().UnixNano() - int64(binary.BigEndian.Uint64(buf)))
				lat.recv.Add(1)
				lat.mu.Lock()
				lat.all = append(lat.all, d)
				lat.mu.Unlock()
			}
		}()
		go func() {
			buf := make([]byte, scalePacket)
			for range c.out {
				binary.BigEndian.PutUint64(buf, uint64(time.Now().UnixNano()))
				if _, err := c.a.pipe.Write(buf); err != nil {
					return
				}
			}
		}()
	}
	time.Sleep(10 * time.Second)
	idle := anchor.stat()

	// window measures the CPU of the anchor over what f does.
	window := func(name string, f func()) {
		lat.take()
		before, sent := anchor.stat(), lat.recv.Load()
		start := time.Now()
		f()
		took := time.Since(start)
		after := anchor.stat()
		got := lat.recv.Load() - sent
		l := lat.take()
		line := fmt.Sprintf("RESULT n=%d phase=%s s=%.1f cpu=%.1f%% received=%d", n, name, took.Seconds(),
			100*(after.CPU-before.CPU).Seconds()/took.Seconds(), got)
		if len(l) > 0 {
			line += fmt.Sprintf(" us/pkt=%.0f p50=%v p95=%v max=%v", float64((after.CPU-before.CPU).Microseconds())/float64(len(l)),
				l[len(l)/2].Round(100*time.Microsecond), l[len(l)*95/100].Round(100*time.Microsecond), l[len(l)-1].Round(time.Millisecond))
		}
		t.Log(line + " " + memLine(after))
	}
	t.Logf("RESULT n=%d requesters=%d targets=%d opened in %v", n, nReq, nTgt, opening.Round(time.Millisecond))
	t.Logf("RESULT n=%d phase=sessions-only %s", n, memLine(base))
	t.Logf("RESULT n=%d phase=circuits-idle %s per-circuit: heap=%.1fKiB stacks=%.1fKiB rss=%.1fKiB goroutines=%.2f", n, memLine(idle),
		per(idle.Heap, base.Heap, n), per(idle.Stacks, base.Stacks, n), per(idle.RSS, base.RSS, n), float64(idle.Goroutines-base.Goroutines)/float64(n))
	traffic := func() {
		window("quiet", func() { time.Sleep(20 * time.Second) })
		window("1pkt/s", func() {
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			start, next := time.Now(), 0
			for time.Since(start) < 30*time.Second {
				<-tick.C
				for due := int(time.Since(start).Seconds() * float64(n)); next < due; next++ {
					select {
					case circuits[next%n].out <- 1:
					default:
					}
				}
			}
			time.Sleep(time.Second)
		})
		window("burst-10pkt", func() {
			for range 3 {
				for _, c := range circuits {
					for range 10 {
						c.out <- 1
					}
				}
				time.Sleep(10 * time.Second)
			}
		})
		window("flood-64", func() { // as much as the anchor forwards, on 64 circuits
			stop := time.After(15 * time.Second)
			var end atomic.Bool
			var wg sync.WaitGroup
			for _, c := range circuits[:64] {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for !end.Load() {
						c.out <- 1
					}
				}()
			}
			<-stop
			end.Store(true)
			wg.Wait()
			time.Sleep(3 * time.Second)
		})
	}
	if os.Getenv(scaleEnv+"_STALL") == "" { // else only what nobody reads
		traffic()
	}
	// Nobody reads: first the targets of every circuit stop, then the requesters, who never read, are
	// written to as well. What the anchor holds then is its worst case.
	// ECHOFOG_ANCHOR_SCALE_STALLSEC is how long the writers push: thousands of sessions need longer to
	// fill what the anchor will take.
	stallFor := 20 * time.Second
	if s, err := strconv.Atoi(os.Getenv(scaleEnv + "_STALLSEC")); err == nil && s > 0 {
		stallFor = time.Duration(s) * time.Second
	}
	stall := func(name string, pick func(*scaleCircuit) Pipe) {
		var wrote atomic.Uint64
		var wg sync.WaitGroup
		for _, c := range circuits {
			wg.Add(1)
			go func() {
				defer wg.Done()
				p := pick(c)
				_ = p.SetWriteDeadline(time.Now().Add(stallFor))
				buf := make([]byte, 16<<10)
				for {
					k, err := p.Write(buf)
					wrote.Add(uint64(k))
					if err != nil {
						return
					}
				}
			}()
		}
		wg.Wait()
		s := anchor.stat()
		t.Logf("RESULT n=%d phase=%s written=%dMiB %s", n, name, wrote.Load()>>20, memLine(s))
		if heapLimit > 0 && (s.Heap > heapLimit || s.Circuits != n) {
			t.Errorf("%s: %d circuits and %d MiB of heap at the anchor, want %d circuits within %d MiB",
				name, s.Circuits, s.Heap>>20, n, heapLimit>>20)
		}
	}
	for _, c := range circuits {
		c.paused.Store(true)
	}
	stall("stall-targets", func(c *scaleCircuit) Pipe { return c.a.pipe })
	stall("stall-both", func(c *scaleCircuit) Pipe { return c.b.pipe })
}

func per(now, before uint64, n int) float64 {
	return (float64(now) - float64(before)) / float64(n) / 1024
}

func memLine(s scaleStat) string {
	return fmt.Sprintf("heap=%dMiB stacks=%dMiB rss=%dMiB peak=%dMiB goroutines=%d circuits=%d",
		s.Heap>>20, s.Stacks>>20, s.RSS>>20, s.Peak>>20, s.Goroutines, s.Circuits)
}
