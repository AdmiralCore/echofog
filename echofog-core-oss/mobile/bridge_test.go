package mobile

import (
	"errors"
	"testing"

	"github.com/echofog/echofog-core/mobile/internal/bridge"
)

// A JSON array is a generic call; a JSON object stays a named command.
func TestCallWithAnArrayGoesThroughTheAllowList(t *testing.T) {
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer Stop()
	tb, err := bridge.New(map[string]any{"Echo": func(s string, n int) (string, error) { return s, nil }})
	if err != nil {
		t.Fatal(err)
	}
	cur.methods = tb

	out, err := Call("Echo", ` ["hi", 1]`)
	if err != nil || out != `"hi"` {
		t.Fatalf("Call(Echo) = %q, %v", out, err)
	}
	// the named commands are not part of the list, and the list is not part of the commands
	if _, err := Call("self", `[]`); !errors.Is(err, bridge.ErrNotAllowed) {
		t.Fatalf("a named command taken as a generic call: %v", err)
	}
	if _, err := Call("Echo", `{}`); err == nil {
		t.Fatal("a listed method ran as a named command")
	}
	if got := call(t, "self", "{}"); got["node"] == "" {
		t.Fatalf("self = %v", got)
	}
}

// The binding lists no method yet (docs/design/android-client.md §2.3): every generic call is refused.
func TestStartListsNoGenericMethod(t *testing.T) {
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer Stop()
	for _, name := range []string{"Register", "ChatSend", "Stop", "self"} {
		if _, err := Call(name, `[]`); !errors.Is(err, bridge.ErrNotAllowed) {
			t.Errorf("Call(%s, []) = %v, want ErrNotAllowed", name, err)
		}
	}
}

func TestGenericCallBeforeStartFails(t *testing.T) {
	if _, err := Call("Echo", `[]`); !errors.Is(err, errNotStarted) {
		t.Fatalf("Call before Start = %v", err)
	}
}
