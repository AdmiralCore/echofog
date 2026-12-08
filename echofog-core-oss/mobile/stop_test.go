package mobile

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// blockedCall starts a node and a command that stays in flight until release is called.
func blockedCall(t *testing.T, dir string) (release func(), done chan error) {
	t.Helper()
	startApp(t, dir, newAppCallbacks(), &xorStore{}, "")
	entered, gate := make(chan struct{}), make(chan struct{})
	addCommand(t, "test_block", func(context.Context, *instance, []byte) (any, error) {
		close(entered)
		<-gate
		return nil, nil
	})
	done = make(chan error, 1)
	go func() {
		_, err := Call("test_block", `{}`)
		done <- err
	}()
	<-entered
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release) // a failed test must not leave the node held
	return release, done
}

func within(t *testing.T, ch chan error, what string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(20 * time.Second):
		t.Fatalf("%s did not return", what)
		return nil
	}
}

// While Stop waits for a command in flight, a new call is refused at once. It must not wait with
// Stop: the app calls from threads it cannot lose, a callback of the command among them.
func TestStopDoesNotMakeNewCallsWait(t *testing.T) {
	release, first := blockedCall(t, t.TempDir())
	stopped := make(chan error, 1)
	go func() { stopped <- Stop() }()

	refused := make(chan error, 1)
	go func() {
		for {
			if _, err := Call("self", `{}`); err != nil {
				refused <- err
				return
			}
			time.Sleep(5 * time.Millisecond) // Stop has not begun yet
		}
	}()
	select {
	case err := <-refused:
		if !errors.Is(err, errNotStarted) {
			t.Fatalf("a call during Stop: %v, want errNotStarted", err)
		}
	case <-time.After(3 * time.Second):
		release()
		t.Fatal("a call made during Stop waits for the command in flight")
	}
	select {
	case err := <-stopped:
		t.Fatalf("Stop did not wait for the command in flight: %v", err)
	default:
	}
	release()
	if err := within(t, first, "the command in flight"); err != nil {
		t.Fatalf("the command in flight: %v", err)
	}
	if err := within(t, stopped, "Stop"); err != nil {
		t.Fatal(err)
	}
}

// A second Stop returns only once the node is closed, and a Start that comes meanwhile opens the
// store only after that.
func TestStartAndStopDuringAStopWaitForIt(t *testing.T) {
	dir := t.TempDir()
	release, first := blockedCall(t, dir)
	stopped := make(chan error, 1)
	go func() { stopped <- Stop() }()
	time.Sleep(200 * time.Millisecond) // the first Stop now waits for the command

	again, started := make(chan error, 1), make(chan error, 1)
	go func() { again <- Stop() }()
	select {
	case err := <-again:
		t.Fatalf("a second Stop returned while the node was still open: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	cfg := `{"data_dir":` + quote(dir) + `}`
	go func() { started <- Start(cfg, newAppCallbacks(), &xorStore{}) }()
	select {
	case err := <-started:
		t.Fatalf("Start returned while the node was still open: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	release()
	for what, ch := range map[string]chan error{
		"the command": first, "the first Stop": stopped, "the second Stop": again, "Start": started,
	} {
		if err := within(t, ch, what); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
}
