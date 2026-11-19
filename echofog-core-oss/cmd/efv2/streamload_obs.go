package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"runtime"
	rpprof "runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Observability of a stream-load node: JSON logs (a ring keeps the last lines for the snapshots),
// pprof over HTTP, a metrics line a second and automatic profile snapshots on an anomaly.

// slRing is an io.Writer that keeps the last window of log lines.
type slRing struct {
	mu    sync.Mutex
	lines []slLine
	w     io.Writer
}

type slLine struct {
	at   time.Time
	text []byte
}

func (r *slRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	r.lines = append(r.lines, slLine{at: time.Now(), text: append([]byte(nil), p...)})
	cut := time.Now().Add(-40 * time.Second)
	i := 0
	for i < len(r.lines) && r.lines[i].at.Before(cut) {
		i++
	}
	r.lines = r.lines[i:]
	r.mu.Unlock()
	if r.w != nil {
		return r.w.Write(p)
	}
	return len(p), nil
}

func (r *slRing) last(d time.Duration) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b bytes.Buffer
	cut := time.Now().Add(-d)
	for _, l := range r.lines {
		if !l.at.Before(cut) {
			b.Write(l.text)
		}
	}
	return b.Bytes()
}

// slLogger builds the JSON logger of a node, writes to <out>/<name>.log and makes it the default, so
// the call layer's own logs (NACK, keyframe, layers, tree changes) land in it.
func slLogger(out, name, level string) (*slog.Logger, *slRing, func(), error) {
	f, err := os.OpenFile(filepath.Join(out, name+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, nil, nil, err
	}
	ring := &slRing{w: f}
	var lv slog.Level
	if err := lv.UnmarshalText([]byte(level)); err != nil {
		lv = slog.LevelInfo
	}
	log := slog.New(slog.NewJSONHandler(ring, &slog.HandlerOptions{Level: lv}).WithAttrs([]slog.Attr{slog.String("node", name)}))
	slog.SetDefault(log)
	return log, ring, func() { _ = f.Close() }, nil
}

// slProc is the process's CPU time and resident memory, from /proc (0 where there is none).
func slProc() (cpuSec float64, rssBytes uint64) {
	if b, err := os.ReadFile("/proc/self/stat"); err == nil {
		s := string(b)
		if i := strings.LastIndexByte(s, ')'); i > 0 {
			f := strings.Fields(s[i+2:])
			if len(f) > 13 {
				u, _ := strconv.ParseFloat(f[11], 64)
				k, _ := strconv.ParseFloat(f[12], 64)
				cpuSec = (u + k) / 100
			}
		}
	}
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		f := strings.Fields(string(b))
		if len(f) > 1 {
			p, _ := strconv.ParseUint(f[1], 10, 64)
			rssBytes = p * uint64(os.Getpagesize())
		}
	}
	return
}

// slProbe is what the metrics loop reads from the node each second.
type slProbe struct {
	Extra func() map[string]any // call-layer counters
	Since func() float64        // ms since the last frame a viewer completed (0: not a viewer or none yet)
}

// slObs runs the pprof server, the metrics loop and the anomaly snapshots of one node.
type slObs struct {
	out, name string
	log       *slog.Logger
	ring      *slRing
	probe     slProbe
	started   time.Time

	mu       sync.Mutex
	baseRSS  uint64
	baseGor  int
	lastSnap time.Time
	snaps    int
	quiet    bool
}

func startObs(ctx context.Context, o *slObs, pprofAddr string) {
	// SL_QUIET=1 turns the profile sampling and the anomaly snapshots off, to tell what the observer costs.
	o.quiet = os.Getenv("SL_QUIET") == "1"
	if !o.quiet {
		runtime.SetBlockProfileRate(10000)
		runtime.SetMutexProfileFraction(100)
	}
	if pprofAddr != "" {
		mux := http.NewServeMux()
		mux.HandleFunc("/debug/pprof/", pprof.Index)
		mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
		srv := &http.Server{Addr: pprofAddr, Handler: mux}
		go func() { _ = srv.ListenAndServe() }()
		go func() { <-ctx.Done(); _ = srv.Close() }()
	}
	o.started = time.Now()
	go o.metrics(ctx)
}

func (o *slObs) metrics(ctx context.Context) {
	f, err := os.OpenFile(filepath.Join(o.out, o.name+".metrics.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		o.log.Error("metrics file", "err", err)
		return
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	tk := time.NewTicker(time.Second)
	defer tk.Stop()
	prevCPU, _ := slProc()
	prevAt := time.Now()
	var prevGC uint32
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tk.C:
			cpu, rss := slProc()
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			gor := runtime.NumGoroutine()
			line := map[string]any{
				"t": now.UnixMilli(), "node": o.name,
				"cpu_pct": (cpu - prevCPU) / now.Sub(prevAt).Seconds() * 100, "rss": rss,
				"goroutines": gor, "heap": ms.HeapAlloc, "gc_n": ms.NumGC,
				"gc_pause_last_us": ms.PauseNs[(ms.NumGC+255)%256] / 1000, "gc_pause_total_ms": ms.PauseTotalNs / 1e6,
			}
			if u := slUDPCounters(); u != nil {
				for k, v := range u {
					line["udp_"+k] = v
				}
			}
			if ms.NumGC > prevGC {
				line["gc_new"] = ms.NumGC - prevGC
			}
			prevCPU, prevAt, prevGC = cpu, now, ms.NumGC
			if o.probe.Extra != nil {
				for k, v := range o.probe.Extra() {
					line[k] = v
				}
			}
			_ = enc.Encode(line)
			o.check(rss, gor)
		}
	}
}

// check looks for an anomaly: RSS up 20 % or goroutines doubled against the level 20 s after the
// start, or a viewer's picture frozen over a second.
func (o *slObs) check(rss uint64, gor int) {
	age := time.Since(o.started)
	o.mu.Lock()
	if age >= 20*time.Second && o.baseRSS == 0 {
		o.baseRSS, o.baseGor = rss, gor
	}
	base, baseG := o.baseRSS, o.baseGor
	o.mu.Unlock()
	switch {
	case base > 0 && rss > base+base/5 && rss > 64<<20:
		o.snapshot(fmt.Sprintf("rss_%dMB_from_%dMB", rss>>20, base>>20))
	case baseG > 0 && gor > baseG*2 && gor > baseG+50:
		o.snapshot(fmt.Sprintf("goroutines_%d_from_%d", gor, baseG))
	case o.probe.Since != nil && age > 15*time.Second:
		if ms := o.probe.Since(); ms > 1000 {
			o.snapshot(fmt.Sprintf("freeze_%dms", int(ms)))
		}
	}
}

// snapshot writes the profiles and the last 30 s of the log into <out>/<name>.snap-N-<why>/. At most
// one a minute and ten in all, so an anomaly that lasts does not fill the disk.
func (o *slObs) snapshot(why string) {
	if o.quiet {
		return
	}
	o.mu.Lock()
	if time.Since(o.lastSnap) < time.Minute || o.snaps >= 10 {
		o.mu.Unlock()
		return
	}
	o.lastSnap = time.Now()
	o.snaps++
	n := o.snaps
	o.mu.Unlock()
	dir := filepath.Join(o.out, fmt.Sprintf("%s.snap-%d-%s", o.name, n, why))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	o.log.Warn("anomaly snapshot", "why", why, "dir", dir)
	_ = os.WriteFile(filepath.Join(dir, "log-last30s.jsonl"), o.ring.last(30*time.Second), 0o644)
	for _, p := range []string{"goroutine", "heap", "allocs", "block", "mutex", "threadcreate"} {
		if f, err := os.Create(filepath.Join(dir, p+".pb.gz")); err == nil {
			if prof := rpprof.Lookup(p); prof != nil {
				_ = prof.WriteTo(f, 0)
			}
			_ = f.Close()
		}
	}
	if f, err := os.Create(filepath.Join(dir, "goroutine.txt")); err == nil {
		_ = rpprof.Lookup("goroutine").WriteTo(f, 2)
		_ = f.Close()
	}
	if f, err := os.Create(filepath.Join(dir, "cpu.pb.gz")); err == nil {
		if rpprof.StartCPUProfile(f) == nil {
			time.Sleep(3 * time.Second)
			rpprof.StopCPUProfile()
		}
		_ = f.Close()
	}
}

// slUDPCounters reads the UDP counters of this network namespace (a container's own): datagrams in and
// out, and those the kernel dropped because a socket's receive buffer was full.
func slUDPCounters() map[string]uint64 {
	b, err := os.ReadFile("/proc/net/snmp")
	if err != nil {
		return nil
	}
	var head []string
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Fields(ln)
		if len(f) < 2 || f[0] != "Udp:" {
			continue
		}
		if head == nil {
			head = f
			continue
		}
		out := map[string]uint64{}
		for i, name := range head {
			if i < len(f) && i > 0 {
				out[name], _ = strconv.ParseUint(f[i], 10, 64)
			}
		}
		return out
	}
	return nil
}
