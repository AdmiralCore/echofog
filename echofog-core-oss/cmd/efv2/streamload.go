package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/apernet/quic-go"
	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	v2app "github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/call/callnet"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// `efv2 streamload` (STREAM-LOAD-1): a headless v2 node that joins a group call and streams or watches.
// It is the product's own path (node.Runtime, app.Calls, the call manager's PublishVideo and its media
// tap), driven by a trace of real encoder frame sizes. The stand in tools/streamload runs many of them,
// each in its own container.

type slConfig struct {
	data, name, role, listenIP string
	listenPort                 int
	suite, cover, siteDir      string
	peersDir, coordName        string
	expect, members            int
	callID                     string
	tracePath, streamID        string
	quality                    string
	scale                      float64
	refSize                    float64
	watch                      []string
	duration, warmup           time.Duration
	startAt                    int64
	churnMin, churnMax         time.Duration
	switchEvery                time.Duration
	slow                       time.Duration
	uploadKbps                 int
	logLevel, out, pprof       string
	streamSeed                 int64
}

func cmdStreamload(args []string) error {
	fs := flag.NewFlagSet("streamload", flag.ContinueOnError)
	var c slConfig
	var watch, churn string
	fs.StringVar(&c.data, "data", "", "profile data directory (efv2 init)")
	fs.StringVar(&c.name, "name", "", "node name (file names, logs)")
	fs.StringVar(&c.role, "role", "viewer", "streamer, viewer, speaker or idle")
	fs.StringVar(&c.listenIP, "listen-ip", "", "IP to listen on (default: the address of the default route)")
	fs.IntVar(&c.listenPort, "listen-port", 7000, "port of the carrier (443 for ws2)")
	fs.StringVar(&c.suite, "suite", "noise3", "carrier the node listens on: noise3, reality2-quic, reality2-tcp or ws2")
	fs.StringVar(&c.cover, "cover", "cover.lab:443", "cover host:port of the camouflaged suites (the name every node resolves to the streamer for ws2)")
	fs.StringVar(&c.siteDir, "site-dir", "", "site of the cover (camouflaged suites; default: a one-page site made in --data)")
	fs.StringVar(&c.peersDir, "peers-dir", "", "shared directory of cards: this node writes <name>.json and reads the others'")
	fs.IntVar(&c.expect, "expect", 1, "wait for this many cards in --peers-dir (this node's included)")
	fs.IntVar(&c.members, "members", 0, "wait for this many members in the room before streaming or watching (0: --expect)")
	fs.StringVar(&c.coordName, "coordinator", "", "name of the node that coordinates the call (default: this one)")
	fs.StringVar(&c.callID, "call-id", "streamload-room", "the invite (room secret)")
	fs.StringVar(&c.tracePath, "trace", "", "trace file (streamer)")
	fs.StringVar(&c.streamID, "stream-id", "", "stream id (streamer; default screen_<name>)")
	fs.StringVar(&c.quality, "quality", "1080p60", "quality preset the stream announces")
	fs.Float64Var(&c.scale, "bitrate-scale", 1, "scale of the trace's frame sizes")
	fs.Float64Var(&c.refSize, "ref-recovery", 0, "streamer: answer ref_invalidate with a recovery frame of this multiple of the mean P frame (0: it cannot, a keyframe)")
	fs.StringVar(&watch, "watch", "", "stream ids to watch, comma separated (viewer)")
	fs.DurationVar(&c.duration, "duration", 5*time.Minute, "how long to run after the start")
	fs.DurationVar(&c.warmup, "warmup", 8*time.Second, "seconds after the first frame left out of the fps figures")
	fs.Int64Var(&c.startAt, "start-at", 0, "unix ms to start the call at (all nodes of a run share it)")
	fs.StringVar(&churn, "churn", "", "viewer leaves and rejoins every MIN-MAX, e.g. 10s-30s")
	fs.DurationVar(&c.switchEvery, "switch-every", 0, "viewer switches between its --watch streams this often")
	fs.DurationVar(&c.slow, "slow", 0, "self-check: every unit takes this long to read")
	fs.IntVar(&c.uploadKbps, "upload-kbps", 100000, "upload capacity the node declares")
	fs.StringVar(&c.logLevel, "log-level", "info", "debug, info, warn")
	fs.StringVar(&c.out, "out", "", "output directory (logs, metrics, summary)")
	fs.StringVar(&c.pprof, "pprof", "", "pprof listen address, e.g. :6060")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if c.data == "" || c.name == "" || c.out == "" || c.peersDir == "" {
		return errors.New("--data, --name, --out and --peers-dir are required")
	}
	if c.role == "streamer" && c.tracePath == "" {
		return errors.New("a streamer needs --trace")
	}
	if c.streamID == "" {
		c.streamID = "screen_" + c.name
	}
	if c.members == 0 {
		c.members = c.expect
	}
	for _, w := range strings.Split(watch, ",") {
		if w = strings.TrimSpace(w); w != "" {
			c.watch = append(c.watch, w)
		}
	}
	if churn != "" {
		lo, hi, ok := strings.Cut(churn, "-")
		var e1, e2 error
		c.churnMin, e1 = time.ParseDuration(lo)
		c.churnMax, e2 = time.ParseDuration(hi)
		if !ok || e1 != nil || e2 != nil || c.churnMin <= 0 || c.churnMax < c.churnMin {
			return fmt.Errorf("--churn %q: want MIN-MAX like 10s-30s", churn)
		}
	}
	if err := os.MkdirAll(c.out, 0o755); err != nil {
		return err
	}
	return runStreamload(c)
}

// slPrepareCover writes the cover of a camouflaged suite into the node file: the name of the cover and a
// one-page site folder, the same fields `efv2 run --cover --site-dir` sets. The certificate is the node's own
// self-signed one (the product's lab fallback), so nothing leaves the stand.
func slPrepareCover(c slConfig) error {
	nf, err := loadNodeFile(c.data)
	if err != nil {
		return err
	}
	site := c.siteDir
	if site == "" {
		site = filepath.Join(c.data, "site")
		if err := os.MkdirAll(site, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(site, "index.html"), []byte("<!doctype html><title>cover</title><p>ok</p>"), 0o644); err != nil {
			return err
		}
	}
	nf.Cover, nf.SiteDir = c.cover, site
	return saveNodeFile(c.data, nf)
}

// slOutIP is the address of the default route: the one a peer on the stand's network dials.
func slOutIP() string {
	conn, err := net.Dial("udp", "10.255.255.255:1")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

// slSigner keeps its own handle of the device key: the call manager's loop signs its leave notice while
// the node shuts down, after the app has let go of its device.
// slPublished counts the RTP packets handed to the call manager, to compare with what the call layer sends.
var slPublished atomic.Uint64

type slSigner struct {
	dev *identity.Device
	pub types.PeerPublicKey
}

func newSLSigner(a *app) slSigner {
	s := slSigner{dev: a.device}
	copy(s.pub[:], a.device.Public()[1:])
	return s
}

func (s slSigner) CreateSignature(d []byte) ([]byte, error) { return s.dev.Sign(d) }
func (s slSigner) GetMyPubKey() types.PeerPublicKey         { return s.pub }

// slEncoder is the capture the call's rate control and keyframe requests reach: the trace's sizes
// follow the rate it asks for, and a request makes the next frame a keyframe.
type slEncoder struct {
	log      *slog.Logger
	baseBps  float64
	bps      atomic.Uint64
	pacer    *slPacer
	forceKey atomic.Bool
	setRate  atomic.Uint64
	keyReqs  atomic.Uint64
	ref      *slRef // nil: it cannot recover without a keyframe
}

func (e *slEncoder) SetBitrate(bps uint64) {
	e.bps.Store(bps)
	e.setRate.Add(1)
	if e.pacer != nil {
		e.pacer.bitrate.Store(bps)
	}
	e.log.Info("encoder: bitrate", "event", "bitrate", "bps", bps)
}

func (e *slEncoder) RequestKeyframe() {
	e.keyReqs.Add(1)
	e.forceKey.Store(true)
	e.log.Info("encoder: keyframe requested", "event", "keyframe_request")
}

func (e *slEncoder) scale() float64 {
	b := e.bps.Load()
	if b == 0 || e.baseBps == 0 {
		return 1
	}
	return float64(b) / e.baseBps
}

type slPlay struct {
	Frames, Keyframes, Late, Forced, Bytes atomic.Uint64
}

// slPlayOut is a slPlay's figures in the summary.
type slPlayOut struct {
	Frames, Keyframes, Late, Forced, Bytes uint64
}

func (p *slPlay) out() *slPlayOut {
	return &slPlayOut{p.Frames.Load(), p.Keyframes.Load(), p.Late.Load(), p.Forced.Load(), p.Bytes.Load()}
}

func runStreamload(c slConfig) error {
	log, ring, closeLog, err := slLogger(c.out, c.name, c.logLevel)
	if err != nil {
		return err
	}
	defer closeLog()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ip := c.listenIP
	if ip == "" {
		ip = slOutIP()
	}
	cover := ""
	if c.suite != "noise3" {
		cover = c.cover
		if err := slPrepareCover(c); err != nil {
			return err
		}
	}
	listeners, err := parseListen(fmt.Sprintf("%s=%s:%d", c.suite, ip, c.listenPort), cover)
	if err != nil {
		return err
	}
	a, err := openApp(ctx, c.data, listeners, log)
	if err != nil {
		return err
	}
	if err := a.rt.Start(ctx); err != nil {
		a.Close(context.Background())
		return err
	}
	defer func() {
		sc, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a.Close(sc)
	}()
	if err := a.WriteCards(ctx); err != nil {
		return err
	}
	own, err := os.ReadFile(filepath.Join(c.data, cardsDirName, "peer.json"))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.peersDir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(c.peersDir, "."+c.name+".tmp")
	if err := os.WriteFile(tmp, own, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(c.peersDir, c.name+".json")); err != nil {
		return err
	}
	selfDev := a.rt.Self().DeviceID
	selfHex := hex.EncodeToString(selfDev[:])
	log.Info("streamload node up", "event", "up", "role", c.role, "ip", ip, "device", selfHex)

	// the other nodes' cards
	var coordHex string
	deadline := time.Now().Add(3 * time.Minute)
	for {
		ents, _ := os.ReadDir(c.peersDir)
		n := 0
		for _, e := range ents {
			if strings.HasSuffix(e.Name(), ".json") && !strings.HasPrefix(e.Name(), ".") {
				n++
			}
		}
		if n >= c.expect {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("only %d of %d cards in %s", n, c.expect, c.peersDir)
		}
		time.Sleep(500 * time.Millisecond)
	}
	ents, _ := os.ReadDir(c.peersDir)
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		doc, err := readCardFile(filepath.Join(c.peersDir, e.Name()))
		if err != nil {
			continue
		}
		raw, derr := base64.StdEncoding.DecodeString(doc.Envelope)
		if derr != nil {
			continue
		}
		if strings.TrimSuffix(e.Name(), ".json") == c.coordName && c.coordName != c.name {
			coordHex = doc.DeviceID
		}
		if doc.DeviceID == selfHex {
			continue
		}
		if err := a.rt.IngestPeerCard(raw); err != nil {
			log.Warn("card refused", "file", e.Name(), "err", err)
		}
	}

	calls, err := v2app.NewCalls(v2app.CallsConfig{Host: a.rt, Signer: newSLSigner(a), Self: types.PeerID(a.device.ID())})
	if err != nil {
		return fmt.Errorf("calls: %w", err)
	}
	calls.SetLifecycle(ctx)
	cm := calls.Manager()
	viewer := newSLViewer(c.slow)
	var announced sync.Map
	cm.OnMedia = viewer.onMedia
	cm.OnStreamAnnounced = func(id string, b types.PeerID, mt string, kbps int) {
		announced.Store(id, true)
		log.Info("stream announced", "event", "stream_announced", "stream", id, "media", mt, "kbps", kbps)
	}
	cm.OnStreamClosed = func(id string) { log.Info("stream closed", "event", "stream_closed", "stream", id) }

	var gen atomic.Uint64
	var play slPlay
	var enc *slEncoder
	var pacer *slPacer
	var tr *slTrace
	probe := slProbe{}
	obs := &slObs{out: c.out, name: c.name, log: log, ring: ring, probe: probe}
	// the transport is taken now: the metrics keep ticking while the node shuts down and a.rt goes away
	callTr := a.rt.CallTransport()
	rt := a.rt
	muxStats := func() map[string]uint64 {
		var d, b, u uint64
		for _, ss := range rt.Status().Sessions {
			d += ss.Stats.DatagramsDropped
			b += ss.Stats.DatagramsBad
			u += ss.Stats.DatagramsUnknown
		}
		// quic_rcv_discarded: DATAGRAM frames the inner QUIC's receive queue could not take (all connections)
		return map[string]uint64{"dropped": d, "bad": b, "unknown": u, "quic_rcv_discarded": quic.DiscardedDatagrams()}
	}
	callStats := func() any {
		if callTr == nil {
			return nil
		}
		return callTr.Stats()
	}
	obs.probe.Extra = func() map[string]any { return slExtra(c, cm, callStats, muxStats, viewer, &play, enc, pacer) }
	if c.role == "viewer" {
		obs.probe.Since = func() float64 {
			var max float64
			for _, v := range viewer.snapshot() {
				if v[0] > 0 && v[2] > max {
					max = v[2]
				}
			}
			return max
		}
	}
	startObs(ctx, obs, c.pprof)

	if c.startAt > 0 {
		if d := time.Until(time.UnixMilli(c.startAt)); d > 0 {
			select {
			case <-time.After(d):
			case <-ctx.Done():
				return nil
			}
		}
	}
	started := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, c.duration)
	defer cancel()

	join := func() error {
		if _, err := calls.Join(c.callID, coordHex, c.uploadKbps, ""); err != nil {
			return err
		}
		log.Info("joined", "event", "join")
		waitFor(runCtx, 90*time.Second, func() bool {
			s, ok := cm.Snapshot()
			return ok && s.Joined && len(s.Members) >= c.members
		})
		s, _ := cm.Snapshot()
		log.Info("room formed", "event", "room", "members", len(s.Members), "want", c.members)
		return nil
	}
	if err := join(); err != nil {
		return err
	}

	switch c.role {
	case "streamer":
		if tr, err = loadTrace(c.tracePath); err != nil {
			return err
		}
		q, err := tree.QualityByID(c.quality)
		if err != nil {
			return err
		}
		if err := cm.StartStream(c.streamID, "screen", q); err != nil {
			return err
		}
		pacer = newSLPacer(func(b []byte) { slPublished.Add(1); cm.PublishLocalRTP(bridge.RoleScreen, b) }, uint64(float64(q.BitrateKbps)*1000))
		enc = &slEncoder{log: log, baseBps: tr.Kbps * 1000 * c.scale, pacer: pacer}
		enc.bps.Store(uint64(enc.baseBps))
		pacer.bitrate.Store(uint64(enc.baseBps))
		if c.refSize > 0 {
			enc.ref = &slRef{fps: tr.FPS}
			cm.SetLocalEncoder(bridge.RoleScreen, slRecEncoder{enc})
		} else {
			cm.SetLocalEncoder(bridge.RoleScreen, enc)
		}
		go playTrace(runCtx, log, tr, c, cm, pacer, enc, &play)
	case "speaker":
		go speak(runCtx, cm)
	case "viewer":
		go watchLoop(runCtx, log, c, calls, viewer, &announced, &gen, join)
	}

	<-runCtx.Done()
	log.Info("run finished", "event", "end", "after", time.Since(started).String())
	return writeSLSummary(c, cm, callStats, muxStats, viewer, &play, enc, pacer, tr, started)
}

func waitFor(ctx context.Context, d time.Duration, ok func() bool) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) && ctx.Err() == nil {
		if ok() {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return ok()
}

// playTrace plays the trace in real time, looping, until the run ends.
func playTrace(ctx context.Context, log *slog.Logger, tr *slTrace, c slConfig, cm *call.CallManager, pacer *slPacer, enc *slEncoder, play *slPlay) {
	noise := slNoise()
	var avgKey, avgP float64
	var nk, np int
	for _, f := range tr.Frames {
		if f.Key {
			avgKey += float64(f.Size)
			nk++
		} else {
			avgP += float64(f.Size)
			np++
		}
	}
	avgKey /= float64(max(nk, 1))
	avgP /= float64(max(np, 1))
	var carry bool // the next base frame is marked a recovery frame too
	var carried uint32
	// the capture sizes its packets as the app does (app_screen.go): one datagram each, never two
	mtu := min(media.VideoUnitBudgetFor(len(c.streamID), callnet.MaxDatagram), 1200)
	if v, err := strconv.Atoi(os.Getenv("SL_MTU")); err == nil && v > 200 { // experiments: a smaller packet than the app's
		mtu = v
	}
	pz := &slPacketizer{mtu: mtu, ssrc: randU32(), seq: uint16(randU32())}
	interval := time.Second / time.Duration(tr.FPS)
	start := time.Now()
	for i := 0; ctx.Err() == nil; i++ {
		due := start.Add(time.Duration(i) * interval)
		if d := time.Until(due); d > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(d):
			}
		} else if -d > interval {
			play.Late.Add(1)
		}
		f := tr.Frames[i%len(tr.Frames)]
		forced := enc.forceKey.Swap(false)
		if forced {
			f = slFrame{Size: int(avgKey), Key: true}
			play.Forced.Add(1)
		}
		tid, disc := l1t3(i, f.Key)
		pz.rec = nil
		if enc.ref != nil {
			base, recovery := enc.ref.next(f.Key)
			switch {
			case f.Key:
				carry = false
			case recovery:
				f.Size = int(avgP * c.refSize)
				pz.rec, carry, carried = &base, tid != 0, base
			case carry && tid == 0:
				base, carry = carried, false
				pz.rec = &base
			}
		}
		f.Size = int(float64(f.Size) * c.scale * enc.scale())
		au := buildAU(f, uint32(i), time.Now().UnixNano(), tid, noise)
		ts := uint32(uint64(i) * 90000 / uint64(tr.FPS))
		pkts := pz.packets(au, ts, tid, disc, f.Key, true)
		pacer.push(pkts)
		play.Frames.Add(1)
		play.Bytes.Add(uint64(len(au)))
		if f.Key {
			play.Keyframes.Add(1)
		}
	}
}

func randU32() uint32 {
	n, _ := rand.Int(rand.Reader, big.NewInt(1<<32))
	return uint32(n.Uint64())
}

// speak sends Opus-sized RTP packets at 50 a second, as a talking member does.
func speak(ctx context.Context, cm *call.CallManager) {
	body := make([]byte, 80)
	_, _ = rand.Read(body)
	pz := &slPacketizer{}
	_ = pz
	seq := uint16(randU32())
	ssrc := randU32()
	cm.SetVADState(true, -30)
	tk := time.NewTicker(20 * time.Millisecond)
	defer tk.Stop()
	for ts := uint32(0); ; ts += 960 {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		pkt := make([]byte, 12+len(body))
		pkt[0], pkt[1] = 0x80, 111
		pkt[2], pkt[3] = byte(seq>>8), byte(seq)
		pkt[4], pkt[5], pkt[6], pkt[7] = byte(ts>>24), byte(ts>>16), byte(ts>>8), byte(ts)
		pkt[8], pkt[9], pkt[10], pkt[11] = byte(ssrc>>24), byte(ssrc>>16), byte(ssrc>>8), byte(ssrc)
		copy(pkt[12:], body)
		seq++
		cm.PublishLocalRTP(bridge.RoleMic, pkt)
	}
}

// watchLoop watches the streams, switches between them and, with --churn, leaves and rejoins.
func watchLoop(ctx context.Context, log *slog.Logger, c slConfig, calls *v2app.Calls, viewer *slViewer, announced *sync.Map,
	gen *atomic.Uint64, join func() error) {
	cm := calls.Manager()
	nominal := 16667 * time.Microsecond
	watchAll := func() {
		for _, id := range c.watch {
			id := id
			waitFor(ctx, 60*time.Second, func() bool { _, ok := announced.Load(id); return ok })
			if err := cm.WatchStream(id); err != nil {
				log.Warn("watch failed", "stream", id, "err", err)
				continue
			}
			viewer.watch(id, nominal, time.Now())
			log.Info("watching", "event", "watch", "stream", id)
		}
	}
	watchAll()
	cur := 0
	var nextSwitch, nextChurn <-chan time.Time
	if c.switchEvery > 0 && len(c.watch) > 1 {
		t := time.NewTicker(c.switchEvery)
		defer t.Stop()
		nextSwitch = t.C
		// watch only the first until the first switch
		for _, id := range c.watch[1:] {
			_ = cm.UnwatchStream(id)
			viewer.unwatch(id, time.Now())
		}
	}
	churnTimer := time.NewTimer(time.Hour)
	if c.churnMax > 0 {
		churnTimer.Reset(c.churnMin + time.Duration(randU32())%max(c.churnMax-c.churnMin, 1))
		nextChurn = churnTimer.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-nextSwitch:
			prev := c.watch[cur]
			cur = (cur + 1) % len(c.watch)
			_ = cm.UnwatchStream(prev)
			viewer.unwatch(prev, time.Now())
			if err := cm.WatchStream(c.watch[cur]); err == nil {
				viewer.watch(c.watch[cur], nominal, time.Now())
				log.Info("switched stream", "event", "switch", "from", prev, "to", c.watch[cur])
			}
		case <-nextChurn:
			log.Info("leaving", "event", "leave")
			_ = calls.Leave()
			time.Sleep(time.Second)
			if err := join(); err != nil {
				log.Warn("rejoin failed", "err", err)
			} else {
				gen.Add(1)
				watchAll()
			}
			churnTimer.Reset(c.churnMin + time.Duration(randU32())%max(c.churnMax-c.churnMin, 1))
		}
	}
}

// slExtra reads the call layer's counters for one metrics line.
func slExtra(c slConfig, cm *call.CallManager, callStats func() any, muxStats func() map[string]uint64, viewer *slViewer, play *slPlay, enc *slEncoder, pacer *slPacer) map[string]any {
	m := map[string]any{"role": c.role, "published_packets": slPublished.Load()}
	st := cm.MediaStats()
	m["video_delivered"], m["audio_delivered"] = st.VideoDelivered, st.AudioDelivered
	m["frag_relayed"], m["duplicates"], m["retransmitted"] = st.FragmentsRelayed, st.Duplicates, st.Retransmitted
	m["nacked_units"], m["recovered"], m["incomplete"] = st.NackedUnits, st.Recovered, st.IncompleteUnits
	m["forged"], m["decrypt_fail"], m["malformed"] = st.Forged, st.DecryptFailures, st.Malformed
	m["ob_sent"], m["ob_dropped"], m["ob_failed"] = st.Outbox.Sent, st.Outbox.Dropped, st.Outbox.Failed
	if cs := callStats(); cs != nil {
		m["callnet"] = cs
	}
	if muxStats != nil {
		m["mux_datagrams"] = muxStats()
	}
	kbps, preset := cm.SendRate()
	m["send_kbps"], m["preset_kbps"] = kbps, preset
	m["keyframes_served"] = cm.KeyframesServed()
	if s, ok := cm.Snapshot(); ok {
		m["members"] = len(s.Members)
		diag := map[string]any{}
		for _, id := range s.Streams {
			if d, ok := cm.StreamDiag(id); ok {
				diag[id] = d
			}
		}
		m["streams"] = diag
	}
	vs := viewer.snapshot()
	if len(vs) > 0 {
		m["view"] = vs
	}
	if enc != nil && enc.ref != nil {
		m["ref"] = enc.ref.counters()
	}
	if pacer != nil {
		m["pacer_backlog"], m["pacer_max_delay_ms"] = pacer.Backlog(), pacer.MaxDelayNS.Load()/1e6
		m["pacer_frames"], m["pacer_bytes"] = pacer.Frames.Load(), pacer.Bytes.Load()
	}
	if play != nil && c.role == "streamer" {
		m["sent_frames"], m["sent_late"] = play.Frames.Load(), play.Late.Load()
		m["forced"] = play.Forced.Load()
	}
	return m
}

type slSummary struct {
	Node       string           `json:"node"`
	Role       string           `json:"role"`
	StartedMS  int64            `json:"started_ms"`
	EndedMS    int64            `json:"ended_ms"`
	Streams    []slStreamResult `json:"streams,omitempty"`
	Counters   map[string]any   `json:"counters"`
	Play       *slPlayOut       `json:"play,omitempty"`
	TraceName  string           `json:"trace,omitempty"`
	TraceFPS   int              `json:"trace_fps,omitempty"`
	TraceKbps  float64          `json:"trace_kbps,omitempty"`
	KeyReqs    uint64           `json:"encoder_keyframe_requests,omitempty"`
	RateSets   uint64           `json:"encoder_bitrate_sets,omitempty"`
	PacerMaxMS int64            `json:"pacer_max_delay_ms,omitempty"`
	Goroutines int              `json:"goroutines_end"`
}

func writeSLSummary(c slConfig, cm *call.CallManager, callStats func() any, muxStats func() map[string]uint64, viewer *slViewer, play *slPlay, enc *slEncoder, pacer *slPacer, tr *slTrace, started time.Time) error {
	s := slSummary{Node: c.name, Role: c.role, StartedMS: started.UnixMilli(), EndedMS: time.Now().UnixMilli(),
		Counters: slExtra(c, cm, callStats, muxStats, viewer, play, enc, pacer), Goroutines: runtime.NumGoroutine()}
	var ids []string
	viewer.mu.Lock()
	for id := range viewer.streams {
		ids = append(ids, id)
	}
	viewer.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		if r, ok := viewer.result(id, c.warmup); ok {
			s.Streams = append(s.Streams, r)
		}
	}
	if c.role == "streamer" {
		s.Play = play.out()
		s.TraceName, s.TraceFPS, s.TraceKbps = tr.Name, tr.FPS, tr.Kbps
		if enc != nil {
			s.KeyReqs, s.RateSets = enc.keyReqs.Load(), enc.setRate.Load()
		}
		if pacer != nil {
			s.PacerMaxMS = pacer.MaxDelayNS.Load() / 1e6
			pacer.close()
		}
	}
	b, _ := json.MarshalIndent(s, "", " ")
	return os.WriteFile(filepath.Join(c.out, c.name+".summary.json"), b, 0o644)
}

var _ = media.FrameVideo
