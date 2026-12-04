package store

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Closing must end even when the engine cannot finish: badger retries a failed memtable flush
// forever, so a data directory that went away, a full disk or a locked file used to hold the process
// open for as long as it lived.

// blockFlush takes the names the next tables would get, so that every flush fails; the returned
// function frees them again.
func blockFlush(t *testing.T, dir string) (unblock func()) {
	t.Helper()
	var made []string
	for i := 1; i <= 400; i++ {
		name := filepath.Join(dir, fmt.Sprintf("%06d.sst", i))
		f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			t.Fatalf("blocking the flush: %v", err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("blocking the flush: %v", err)
		}
		made = append(made, name)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for _, name := range made {
				_ = os.Remove(name)
			}
		})
	}
}

// copyAsLeft copies the directory as a process that exits now leaves it, without the lock file and
// without the files that block the flush.
func copyAsLeft(t *testing.T, dir string) string {
	t.Helper()
	out := t.TempDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() || e.Name() == "LOCK" || (strings.HasSuffix(e.Name(), ".sst") && info.Size() == 0) {
			continue
		}
		in, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("copying %s: %v", e.Name(), err)
		}
		dst, err := os.Create(filepath.Join(out, e.Name()))
		if err == nil {
			_, err = io.Copy(dst, in)
			err = errors.Join(err, dst.Close())
		}
		_ = in.Close()
		if err != nil {
			t.Fatalf("copying %s: %v", e.Name(), err)
		}
	}
	return out
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func closeWithin(t *testing.T, st *Store, d time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- st.Close() }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		t.Fatalf("Close did not return within %s", d)
		return nil
	}
}

func refusedWithin(t *testing.T, st *Store, d time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- st.Store("t").Put([]byte("late"), []byte("v")) }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("a write after Close: %v, want ErrClosed", err)
		}
	case <-time.After(d):
		t.Fatalf("a write after Close hangs")
	}
}

// finishInBackground waits for the abandoned close to let go of the directory and reopens it.
func finishInBackground(t *testing.T, dir string, seed byte) *Store {
	t.Helper()
	key := testKey(t, seed)
	deadline := time.Now().Add(30 * time.Second)
	for {
		st, err := Open(Options{Dir: dir, Key: key})
		if err == nil {
			t.Cleanup(func() { _ = st.Close() })
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("the directory was not released after the fault went away: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func wantRecords(t *testing.T, st *Store, keys []string) {
	t.Helper()
	kv := st.Store("t")
	for _, k := range keys {
		if _, err := kv.Get([]byte(k)); err != nil {
			t.Fatalf("acknowledged record %s of %d: %v", k, len(keys), err)
		}
	}
}

func TestCloseReturnsWhenTheFlushCannotFinish(t *testing.T) {
	dir := t.TempDir()
	log := &syncBuffer{}
	st, err := Open(Options{Dir: dir, Key: testKey(t, 7), CloseTimeout: 2 * time.Second, Log: slog.New(slog.NewTextHandler(log, nil))})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	var keys []string
	for i := range 20 {
		k := fmt.Sprintf("k%02d", i)
		if err := st.Store("t").Put([]byte(k), []byte("value")); err != nil {
			t.Fatalf("Put: %v", err)
		}
		keys = append(keys, k)
	}
	unblock := blockFlush(t, dir)
	t.Cleanup(func() { unblock(); _ = st.Close() })

	if err := closeWithin(t, st, 5*time.Second); !errors.Is(err, ErrCloseTimeout) {
		t.Fatalf("Close: %v, want ErrCloseTimeout", err)
	}
	if got := log.String(); !strings.Contains(got, "close did not finish") || !strings.Contains(got, "flushing memtable") {
		t.Fatalf("the log does not say why: %q", got)
	}
	refusedWithin(t, st, time.Second)
	if err := closeWithin(t, st, time.Second); !errors.Is(err, ErrCloseTimeout) {
		t.Fatalf("second Close: %v", err)
	}

	// the process ends here: what it leaves on disk opens and holds every record
	left, err := Open(Options{Dir: copyAsLeft(t, dir), Key: testKey(t, 7)})
	if err != nil {
		t.Fatalf("opening what an exit leaves: %v", err)
	}
	wantRecords(t, left, keys)
	if err := left.Close(); err != nil {
		t.Fatalf("Close of the copy: %v", err)
	}

	unblock()
	wantRecords(t, finishInBackground(t, dir, 7), keys)
}

// The case seen on the load stand: the data directory is removed while the node is still closing.
func TestCloseReturnsWhenTheDirectoryIsGone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not remove the files of an open database")
	}
	dir := filepath.Join(t.TempDir(), "v2")
	log := &syncBuffer{}
	st, err := Open(Options{Dir: dir, Key: testKey(t, 10), CloseTimeout: 2 * time.Second, Log: slog.New(slog.NewTextHandler(log, nil))})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := st.Store("t").Put([]byte("k"), []byte("v")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	// the directory comes back at the end, so that the abandoned close can finish
	t.Cleanup(func() {
		_ = os.MkdirAll(dir, 0o700)
		_ = st.Close()
		time.Sleep(3 * time.Second)
	})
	if err := closeWithin(t, st, 5*time.Second); !errors.Is(err, ErrCloseTimeout) {
		t.Fatalf("Close: %v, want ErrCloseTimeout", err)
	}
	if got := log.String(); !strings.Contains(got, "no such file or directory") {
		t.Fatalf("the log does not name the cause: %q", got)
	}
}

// load writes and reads until the store refuses; it records every acknowledged write.
type load struct {
	wg    sync.WaitGroup
	mu    sync.Mutex
	acked []string
	n     atomic.Int64
}

func startLoad(st *Store) *load {
	l := &load{}
	value := bytes.Repeat([]byte{0x5a}, 16<<10)
	for w := range 4 {
		l.wg.Add(2)
		go func() {
			defer l.wg.Done()
			for i := 0; ; i++ {
				k := fmt.Sprintf("w%d-%06d", w, i)
				if err := st.Store("t").Put([]byte(k), value); err != nil {
					return
				}
				l.mu.Lock()
				l.acked = append(l.acked, k)
				l.mu.Unlock()
				l.n.Add(1)
				time.Sleep(time.Millisecond)
			}
		}()
		go func() {
			defer l.wg.Done()
			for {
				if _, err := st.Store("t").Scan(nil, 4); err != nil {
					return
				}
				time.Sleep(time.Millisecond)
			}
		}()
	}
	return l
}

func (l *load) wait(t *testing.T) []string {
	t.Helper()
	done := make(chan struct{})
	go func() { l.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the load did not stop")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.acked
}

// A flush that fails while the node is busy fills the memtables, and the writers then wait inside the
// engine; Close must not wait for them without end.
func TestCloseUnderLoadWithAStuckFlushIsBounded(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(Options{Dir: dir, Key: testKey(t, 8), MemCapMB: 32, CloseTimeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	unblock := blockFlush(t, dir)
	l := startLoad(st)
	t.Cleanup(func() { unblock(); _ = st.Close(); l.wg.Wait() })

	// wait until the writers stand still
	deadline := time.Now().Add(60 * time.Second)
	for last := int64(-1); ; {
		now := l.n.Load()
		if now > 0 && now == last {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the writers never stalled (%d writes)", now)
		}
		last = now
		time.Sleep(700 * time.Millisecond)
	}

	if err := closeWithin(t, st, 5*time.Second); !errors.Is(err, ErrCloseTimeout) {
		t.Fatalf("Close: %v, want ErrCloseTimeout", err)
	}
	refusedWithin(t, st, time.Second)

	unblock()
	keys := l.wait(t)
	wantRecords(t, finishInBackground(t, dir, 8), keys)
}

func TestCloseUnderLoadFinishesAndKeepsTheWrites(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(Options{Dir: dir, Key: testKey(t, 9), MemCapMB: 32})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	l := startLoad(st)
	t.Cleanup(func() { _ = st.Close() })
	for l.n.Load() < 600 { // more than one memtable
		time.Sleep(10 * time.Millisecond)
	}
	if err := closeWithin(t, st, 5*time.Second); err != nil {
		t.Fatalf("Close: %v", err)
	}
	keys := l.wait(t)
	wantRecords(t, finishInBackground(t, dir, 9), keys)
}
