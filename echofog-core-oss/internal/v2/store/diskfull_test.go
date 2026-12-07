package store

import (
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/secret"
)

// With no room left nothing is written, not even in part; what is stored reads and may be deleted.
func TestDiskFullRefusesWrites(t *testing.T) {
	key := secret.New(make([]byte, 32))
	defer key.Destroy()
	var free atomic.Uint64
	free.Store(1 << 40)
	st, err := Open(Options{Dir: filepath.Join(t.TempDir(), "v2"), Key: key,
		FreeSpace: func(string) (uint64, error) { return free.Load(), nil }, SpaceEvery: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	kv := st.Store("a")
	if err := kv.Put([]byte("old"), []byte("1")); err != nil {
		t.Fatal(err)
	}
	free.Store(1 << 20)
	if err := kv.Put([]byte("new"), []byte("2")); !errors.Is(err, ErrDiskFull) {
		t.Fatalf("Put on a full disk: %v", err)
	}
	if err := kv.PutTTL([]byte("new"), []byte("2"), time.Hour); !errors.Is(err, ErrDiskFull) {
		t.Fatalf("PutTTL on a full disk: %v", err)
	}
	b := kv.(Batcher)
	if err := b.ApplyBatch([]Entry{{Key: []byte("new"), Value: []byte("2")}}, [][]byte{[]byte("old")}); !errors.Is(err, ErrDiskFull) {
		t.Fatalf("batch on a full disk: %v", err)
	}
	if v, err := kv.Get([]byte("old")); err != nil || string(v) != "1" {
		t.Fatalf("the refused batch changed the store: %q %v", v, err)
	}
	if err := b.ApplyBatch(nil, [][]byte{[]byte("old")}); err != nil {
		t.Fatalf("deleting on a full disk: %v", err)
	}
	free.Store(1 << 40)
	if err := kv.Put([]byte("new"), []byte("2")); err != nil {
		t.Fatalf("after room appeared: %v", err)
	}
}

// A store opened to be armed later takes the writes of a start whatever the room, and refuses from Arm on.
func TestDiskFullArmedAfterStart(t *testing.T) {
	key := secret.New(make([]byte, 32))
	defer key.Destroy()
	st, err := Open(Options{Dir: filepath.Join(t.TempDir(), "v2"), Key: key, ArmLater: true,
		FreeSpace: func(string) (uint64, error) { return 0, nil }, SpaceEvery: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Store("a").Put([]byte("start"), []byte("1")); err != nil {
		t.Fatalf("a write of the start: %v", err)
	}
	st.Arm()
	if err := st.Store("a").Put([]byte("later"), []byte("1")); !errors.Is(err, ErrDiskFull) {
		t.Fatalf("after Arm: %v", err)
	}
}
