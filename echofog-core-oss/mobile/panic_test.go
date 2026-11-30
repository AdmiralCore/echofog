package mobile

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// addCommand adds a command for the time of one test.
func addCommand(t *testing.T, name string, fn command) {
	t.Helper()
	commands[name] = fn
	t.Cleanup(func() { delete(commands, name) })
}

type panicsOnEncode struct{}

func (panicsOnEncode) MarshalJSON() ([]byte, error) { panic("boom with hunter2-secret") }

// A panic that leaves an exported function ends the app's process. In a command, or while its result
// is encoded, it becomes an error; the node keeps running and stops cleanly.
func TestPanicInACommandBecomesAnError(t *testing.T) {
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	addCommand(t, "test_panic", func(context.Context, *instance, []byte) (any, error) {
		panic("boom with hunter2-secret")
	})
	addCommand(t, "test_panic_encode", func(context.Context, *instance, []byte) (any, error) {
		return panicsOnEncode{}, nil
	})
	for _, name := range []string{"test_panic", "test_panic_encode"} {
		out, err := Call(name, `{}`)
		if !errors.Is(err, errCommandPanic) || out != "" {
			t.Fatalf("Call(%s) = %q, %v; want errCommandPanic", name, out, err)
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("the error repeats the panic value: %v", err)
		}
	}
	if _, err := Call("self", "{}"); err != nil {
		t.Fatalf("the node does not answer after a panic: %v", err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- Stop() }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Stop hung: the panicked call still holds the node")
	}
}
