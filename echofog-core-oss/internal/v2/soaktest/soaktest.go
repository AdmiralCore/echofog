// Package soaktest is for the tests that repeat what a node does and ask that the process hold no more
// at the end than it did early on. Only tests import it.
package soaktest

import (
	"bytes"
	"flag"
	"fmt"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	// Hours is how many times a soak repeats its hour, Warm how many go by before the first mark.
	Hours = 24
	Warm  = 3
	// slack is how many goroutines the count may be above the early marks: it is steady to a few, and
	// one left by each of a day's calls is already 30.
	slack = 20
)

// Only skips a soak unless it was asked for by name (go test -run LeakSoak).
func Only(t testing.TB) {
	if testing.Short() || !strings.Contains(flag.Lookup("test.run").Value.String(), "LeakSoak") {
		t.Skip("a soak: run it with -run LeakSoak")
	}
	runtime.MemProfileRate = 512 // before the soak allocates: see Day's except
}

type mark struct {
	goroutines int
	heap       uint64
	held       uint64 // what is weighed: the heap, or what of it is outside the excepted
	stacks     map[string]int
}

// live is the sampled size of what is still held, leaving out what was allocated under a function
// whose name has one of the parts.
func live(except []string) uint64 {
	n, _ := runtime.MemProfile(nil, false)
	rec := make([]runtime.MemProfileRecord, n+500)
	n, _ = runtime.MemProfile(rec, false)
	var sum int64
next:
	for _, r := range rec[:n] {
		frames := runtime.CallersFrames(r.Stack())
		for {
			f, more := frames.Next()
			for _, part := range except {
				if strings.Contains(f.Function, part) {
					continue next
				}
			}
			if !more {
				break
			}
		}
		sum += r.InUseBytes()
	}
	return uint64(max(sum, 0))
}

// take waits until the goroutines stop going away, then collects.
func take(except []string) mark {
	n := runtime.NumGoroutine()
	for quiet, i := 0, 0; i < 100 && quiet < 10; i++ {
		time.Sleep(100 * time.Millisecond)
		if m := runtime.NumGoroutine(); m < n {
			n, quiet = m, 0
		} else {
			quiet++
		}
	}
	// a few rounds: what finalizers and cleanups let go of is free only a collection later
	for range 5 {
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	// the bytes still alive, not the spans they lie in: on a heap of a few MB the half-empty spans alone
	// move by a quarter
	held := ms.HeapAlloc
	if len(except) > 0 {
		held = live(except)
	}
	return mark{goroutines: runtime.NumGoroutine(), heap: ms.HeapInuse, held: held, stacks: stacks()}
}

// stacks counts the goroutines by where they stand.
func stacks() map[string]int {
	var b bytes.Buffer
	_ = pprof.Lookup("goroutine").WriteTo(&b, 1)
	out := map[string]int{}
	for _, block := range strings.Split(b.String(), "\n\n") {
		var n int
		var where []string
		for _, l := range strings.Split(block, "\n") {
			if i := strings.Index(l, " @ "); i > 0 {
				_, _ = fmt.Sscanf(l[:i], "%d", &n)
			} else if f := strings.Fields(l); len(f) >= 4 && f[0] == "#" {
				where = append(where, f[2]+" "+f[3][strings.LastIndex(f[3], "/")+1:])
			}
		}
		if n > 0 {
			out[strings.Join(where, " | ")] += n
		}
	}
	return out
}

func grown(a, b map[string]int) string {
	var lines []string
	for k, n := range b {
		if d := n - a[k]; d > 0 {
			lines = append(lines, fmt.Sprintf("+%d %s", d, k))
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// Day runs the hour Hours times and fails the test if the goroutines or the heap grew: the goroutines
// by more than a few, the live heap by more than a tenth of the first heap in use. A soak whose data is meant
// to grow names in except the functions that hold it, and then what is held outside them may grow by a
// tenth of the first heap.
func Day(t testing.TB, hour func(h int), except ...string) {
	t.Helper()
	for h := range Warm {
		hour(h)
	}
	first := take(except)
	t.Logf("after hour %2d: goroutines %d, heap %d KB, weighed %d KB", Warm, first.goroutines, first.heap>>10, first.held>>10)
	// the count falls for a moment when something idle closes: the bound is the highest of the early marks
	most, last := first.goroutines, first
	for h := Warm; h < Hours; h++ {
		hour(h)
		if (h+1)%Warm == 0 {
			last = take(except)
			t.Logf("after hour %2d: goroutines %d, heap %d KB, weighed %d KB", h+1, last.goroutines, last.heap>>10, last.held>>10)
			if h+1 <= 3*Warm {
				most = max(most, last.goroutines)
			}
		}
	}
	if last.goroutines > most+slack {
		t.Errorf("goroutines grew from %d to %d:\n%s", most, last.goroutines, grown(first.stacks, last.stacks))
	}
	if last.held > first.held+first.heap/10 {
		t.Errorf("held memory grew from %d KB to %d KB (the heap was %d KB)", first.held>>10, last.held>>10, first.heap>>10)
	}
}
