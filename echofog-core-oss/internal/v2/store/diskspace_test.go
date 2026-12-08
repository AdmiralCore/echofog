package store

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// A question about free space can take seconds on a busy disk. Only the writer that asks may wait for it: the others,
// among them a stop that saves what it has, go by the last answer.
func TestSlowFreeSpaceHoldsOnlyTheAsker(t *testing.T) {
	asked, answer := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	free := func(string) (uint64, error) {
		if calls.Add(1) == 1 {
			close(asked)
			<-answer
		}
		return 1 << 40, nil
	}
	st, err := Open(Options{Dir: filepath.Join(t.TempDir(), "v2"), Key: testKey(t, 31), FreeSpace: free, SpaceEvery: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	kv := st.Store("a")

	first := make(chan error, 1)
	go func() { first <- kv.Put([]byte("first"), []byte("1")) }()
	<-asked

	second := make(chan error, 1)
	go func() { second <- kv.Put([]byte("second"), []byte("2")) }()
	select {
	case err := <-second:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("a writer waits for the question another one is asking")
	}
	close(answer)
	if err := <-first; err != nil {
		t.Error(err)
	}
}
