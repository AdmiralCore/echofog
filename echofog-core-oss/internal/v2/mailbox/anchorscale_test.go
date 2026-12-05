package mailbox

import (
	"bytes"
	"encoding/binary"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func scaleCPU() time.Duration {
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

func scaleRSS() uint64 {
	b, _ := os.ReadFile("/proc/self/status")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "VmRSS:" {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			return n >> 10
		}
	}
	return 0
}

// The mail of an anchor under 200 deposits a second, measured by hand (no wire, the store on disk):
//
//	ECHOFOG_ANCHOR_SCALE=mail GOMAXPROCS=1 taskset -c 0 go test -run AnchorScaleMail -v ./internal/v2/mailbox/
func TestAnchorScaleMail(t *testing.T) {
	if os.Getenv("ECHOFOG_ANCHOR_SCALE") == "" {
		t.Skip("set ECHOFOG_ANCHOR_SCALE")
	}
	const queues, rate, size, took = 1000, 200, 1024, 60 * time.Second
	f := newFixture(t, func(c *Config) {
		l := AnchorLimits()
		c.Limits = &l
		c.Now = time.Now
	})
	ids := make([][]byte, queues)
	for i := range ids {
		ids[i] = bytes.Repeat([]byte{0x90}, QueueSize)
		binary.BigEndian.PutUint32(ids[i], uint32(i))
		p := f.peer(1)
		p.Node[1], p.Node[2] = byte(i), byte(i>>8)
		if _, err := f.srv.CreateQueue(p, QueueCreate{Req: 1, Queue: ids[i], AuthKey: f.authKey()}); err != nil {
			t.Fatalf("queue %d: %v", i, err)
		}
	}
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	t.Logf("RESULT mail idle: heap=%dMiB rss=%dMiB", m.HeapAlloc>>20, scaleRSS())
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		lat     []time.Duration
		refused int
	)
	cpu, start := scaleCPU(), time.Now()
	tick := time.NewTicker(time.Second / rate)
	defer tick.Stop()
	for i := 0; time.Since(start) < took; i++ {
		<-tick.C
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := f.otherPeer(2)
			p.Node[1] = byte(i % 200)
			began := time.Now()
			st, _, err := f.srv.Deposit(p, Deposit{Req: 1, Queue: ids[i%queues], Blob: binary.BigEndian.AppendUint64(make([]byte, size-8), uint64(i))})
			d := time.Since(began)
			mu.Lock()
			defer mu.Unlock()
			lat = append(lat, d)
			if err != nil || st != StatusStored {
				refused++
			}
		}()
	}
	wg.Wait()
	used, wall := scaleCPU()-cpu, time.Since(start)
	runtime.GC()
	runtime.ReadMemStats(&m)
	slices.Sort(lat)
	t.Logf("RESULT mail %d deposits in %.0fs: cpu=%.1f%% us/deposit=%d p50=%v p95=%v max=%v refused=%d heap=%dMiB rss=%dMiB",
		len(lat), wall.Seconds(), 100*used.Seconds()/wall.Seconds(), used.Microseconds()/int64(len(lat)),
		lat[len(lat)/2], lat[len(lat)*95/100], lat[len(lat)-1], refused, m.HeapAlloc>>20, scaleRSS())
}
