package mobile

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// appCallbacks is the app side of the binding: it records what the core asks of it.
type appCallbacks struct {
	fakeCallbacks
	mu     sync.Mutex
	events []string
	got    chan string
	block  chan struct{} // when set, OnEvent waits on it
	addrs  string
	asked  int
}

func newAppCallbacks() *appCallbacks {
	return &appCallbacks{got: make(chan string, 256), addrs: "127.0.0.1\n"}
}

func (a *appCallbacks) OnEvent(j string) {
	if a.block != nil {
		<-a.block
	}
	a.mu.Lock()
	a.events = append(a.events, j)
	a.mu.Unlock()
	select {
	case a.got <- j:
	default:
	}
}

func (a *appCallbacks) LocalAddrs() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked++
	return a.addrs
}

func (a *appCallbacks) setAddrs(s string) { a.mu.Lock(); a.addrs = s; a.mu.Unlock() }
func (a *appCallbacks) timesAsked() int   { a.mu.Lock(); defer a.mu.Unlock(); return a.asked }

// xorStore stands for the Android Keystore: it "wraps" with a fixed key, so a blob never equals
// its secret.
type xorStore struct {
	wraps, unwraps int
	last           []byte // the last secret handed to Wrap
}

func (x *xorStore) Wrap(secret, entropy []byte) ([]byte, error) {
	x.wraps++
	x.last = append([]byte(nil), secret...)
	out := append([]byte("KS1"), secret...)
	for i := 3; i < len(out); i++ {
		out[i] ^= 0x5a
	}
	return out, nil
}

func (x *xorStore) Unwrap(blob, entropy []byte) ([]byte, error) {
	x.unwraps++
	out := append([]byte(nil), blob[3:]...)
	for i := range out {
		out[i] ^= 0x5a
	}
	return out, nil
}

func startApp(t *testing.T, dir string, cb Callbacks, ss SecretStore, extra string) {
	t.Helper()
	cfg := `{"data_dir":` + quote(dir) + extra + `}`
	if err := Start(cfg, cb, ss); err != nil {
		t.Fatalf("Start: %v", err)
	}
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

func call(t *testing.T, cmd, args string) map[string]any {
	t.Helper()
	out, err := Call(cmd, args)
	if err != nil {
		t.Fatalf("Call(%s): %v", cmd, err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("Call(%s) = %q: %v", cmd, out, err)
	}
	return m
}

// The identity survives a restart, sealed with the keystore; the phrase is never on disk in clear.
func TestIdentityPersistsSealedByTheKeystore(t *testing.T) {
	dir := t.TempDir()
	ss := &xorStore{}
	startApp(t, dir, newAppCallbacks(), ss, "")
	first := call(t, "self", "{}")
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	startApp(t, dir, newAppCallbacks(), ss, "")
	second := call(t, "self", "{}")
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if first["node"] == "" || first["node"] != second["node"] {
		t.Fatalf("node id changed over a restart: %v -> %v", first["node"], second["node"])
	}
	if first["device"] != second["device"] {
		t.Fatalf("device id changed over a restart: %v -> %v", first["device"], second["device"])
	}
	if ss.wraps == 0 || ss.unwraps == 0 {
		t.Fatalf("the keystore was not used: wraps %d unwraps %d", ss.wraps, ss.unwraps)
	}
	if len(ss.last) == 0 {
		t.Fatal("the keystore saw no secret")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && !st.IsDir() {
			if b, _ := os.ReadFile(f); bytes.Contains(b, ss.last) {
				t.Fatalf("%s holds the recovery phrase in clear", f)
			}
		}
	}
}

// Without a keystore and without a phrase from the app nothing is kept: Start fails closed.
func TestStartWithoutKeystoreOrPhraseFailsClosed(t *testing.T) {
	err := Start(`{"data_dir":`+quote(t.TempDir())+`}`, newAppCallbacks(), nil)
	if err == nil {
		_ = Stop()
		t.Fatal("Start without a keystore or a phrase succeeded")
	}
}

func TestPhraseFromTheAppIsTheSameAccount(t *testing.T) {
	phrase, err := NewMnemonic()
	if err != nil || len(strings.Fields(phrase)) != 12 {
		t.Fatalf("NewMnemonic = %q, %v", phrase, err)
	}
	ids := map[string]bool{}
	for i := 0; i < 2; i++ {
		startApp(t, t.TempDir(), newAppCallbacks(), nil, `,"mnemonic":`+quote(phrase))
		ids[call(t, "self", "{}")["node"].(string)] = true
		if err := Stop(); err != nil {
			t.Fatal(err)
		}
	}
	if len(ids) != 1 {
		t.Fatalf("the same phrase gave %d node ids", len(ids))
	}
}

func TestCommands(t *testing.T) {
	if _, err := Call("status", "{}"); err == nil {
		t.Fatal("Call before Start succeeded")
	}
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer Stop()
	st := call(t, "status", "{}")
	if st["Running"] != true {
		t.Fatalf("status = %v", st)
	}
	var list []any
	out, err := Call("contacts", "{}")
	if err != nil || json.Unmarshal([]byte(out), &list) != nil || len(list) != 0 {
		t.Fatalf("contacts = %q, %v", out, err)
	}
	if _, err := Call("no_such_command", "{}"); err == nil {
		t.Fatal("an unknown command succeeded")
	}
	if _, err := Call("set_alias", `{"node":1}`); err == nil {
		t.Fatal("a badly typed argument succeeded")
	}
	if _, err := Call("set_alias", `{"node":"00","alias":"a","extra":1}`); err == nil {
		t.Fatal("an unknown argument field was accepted")
	}
	if _, err := Call("link_preview", `{"text":"not a link"}`); err == nil {
		t.Fatal("a non-link was previewed")
	}
}

func TestBackgroundReachesTheRuntimeAndTheApp(t *testing.T) {
	cb := newAppCallbacks()
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer Stop()
	if err := Background("limited"); err != nil {
		t.Fatal(err)
	}
	if got := string(cur.rt.Background()); got != "limited" {
		t.Fatalf("runtime background = %q", got)
	}
	if err := Background("sleeping"); err == nil {
		t.Fatal("an unknown state was accepted")
	}
	if err := Background("foreground"); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, cb, "node.background")
}

func waitEvent(t *testing.T, cb *appCallbacks, kind string) map[string]any {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case j := <-cb.got:
			var m map[string]any
			if err := json.Unmarshal([]byte(j), &m); err != nil {
				t.Fatalf("event is not JSON: %q", j)
			}
			if m["kind"] == kind {
				return m
			}
		case <-deadline:
			t.Fatalf("no %s event", kind)
		}
	}
}

func TestNetworkChangedRereadsTheAddresses(t *testing.T) {
	cb := newAppCallbacks()
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer Stop()
	before := cb.timesAsked()
	cb.setAddrs("10.0.0.7\n")
	if err := NetworkChanged(); err != nil {
		t.Fatal(err)
	}
	if cb.timesAsked() <= before {
		t.Fatal("LocalAddrs was not asked after NetworkChanged")
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if err := NetworkChanged(); err == nil {
		t.Fatal("NetworkChanged without a running node succeeded")
	}
}

// A callback that never returns must not stop the core: events are dropped, not waited for.
func TestSlowEventCallbackDoesNotBlockTheCore(t *testing.T) {
	cb := newAppCallbacks()
	cb.block = make(chan struct{})
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	done := make(chan struct{})
	go func() {
		for i := 0; i < 300; i++ { // more than the queue holds
			_ = Background("limited")
			_ = Background("foreground")
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		close(cb.block)
		t.Fatal("the core blocked on a slow OnEvent")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- Stop() }()
	close(cb.block)
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Stop hung on a slow OnEvent")
	}
}

// AD1: the binding reaches neither pkg/node nor the v1 network trees.
func TestBindingDependsOnNoV1Node(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	for _, p := range strings.Fields(string(out)) {
		for _, bad := range []string{"/pkg/node", "/pkg/api/node", "/internal/p2p", "/internal/proto/"} {
			if strings.Contains(p, "echofog-core"+bad) || strings.HasSuffix(p, "echofog-core"+strings.TrimSuffix(bad, "/")) {
				t.Errorf("mobile depends on %s", p)
			}
		}
	}
}

type panicCallbacks struct{ appCallbacks }

func (p *panicCallbacks) OnEvent(string) { panic("app callback failed") }

// A callback that panics is the app's problem: the core keeps running and stops cleanly.
func TestPanickingEventCallbackIsContained(t *testing.T) {
	cb := &panicCallbacks{appCallbacks: *newAppCallbacks()}
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	for i := 0; i < 5; i++ {
		if err := Background("limited"); err != nil {
			t.Fatal(err)
		}
		if err := Background("foreground"); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond) // the pump delivers and recovers
	if _, err := Call("status", "{}"); err != nil {
		t.Fatalf("the core stopped after a panicking callback: %v", err)
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownArgumentFieldIsRefusedEverywhere(t *testing.T) {
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer Stop()
	for _, cmd := range []string{"self", "status", "contacts", "conversations", "access"} {
		if _, err := Call(cmd, `{"surprise":1}`); err == nil {
			t.Errorf("%s accepted an unknown field", cmd)
		}
	}
}

func TestDoubleStartAndIdleStop(t *testing.T) {
	if err := Stop(); err != nil {
		t.Fatalf("Stop with nothing running: %v", err)
	}
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer Stop()
	err := Start(`{"data_dir":`+quote(t.TempDir())+`}`, newAppCallbacks(), &xorStore{})
	if err == nil {
		t.Fatal("a second Start succeeded")
	}
	if _, err := Call("self", "{}"); err != nil {
		t.Fatalf("the first node was disturbed by the refused Start: %v", err)
	}
}

func TestNetworkChangedMovesTheNetworkID(t *testing.T) {
	cb := newAppCallbacks()
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer Stop()
	if err := NetworkChanged(); err != nil {
		t.Fatal(err)
	}
	first := cur.rt.NetworkID()
	cb.setAddrs("10.9.9.9\n")
	if err := NetworkChanged(); err != nil {
		t.Fatal(err)
	}
	if second := cur.rt.NetworkID(); second == first || second == "" {
		t.Fatalf("network id did not follow the addresses: %q -> %q", first, second)
	}
}

// Calls that arrive while the node stops end with an error, never with a panic or a closed store.
func TestCallsRacingStopDoNotPanic(t *testing.T) {
	for round := 0; round < 3; round++ {
		startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
		var wg sync.WaitGroup
		stop := make(chan struct{})
		for g := 0; g < 6; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
					}
					switch g % 3 {
					case 0:
						_, _ = Call("self", "{}")
						_, _ = Call("contacts", "{}")
					case 1:
						_ = Background("limited")
						_ = Background("foreground")
					default:
						_ = NetworkChanged()
						_, _ = Dial(`{"envelope":"!"}`)
					}
				}
			}(g)
		}
		time.Sleep(50 * time.Millisecond)
		if err := Stop(); err != nil {
			t.Fatal(err)
		}
		close(stop)
		wg.Wait()
	}
}

// A Stop that begins while a command runs waits for it: the command sees a live account and store.
func TestStopWaitsForACommandInFlight(t *testing.T) {
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	stopped := make(chan error, 1)
	var once sync.Once
	callHook = func() {
		once.Do(func() {
			go func() { stopped <- Stop() }()
			time.Sleep(200 * time.Millisecond) // Stop is now waiting for this command
		})
	}
	defer func() { callHook = nil }()
	out, err := Call("self", "{}")
	if err != nil || out == "" {
		t.Fatalf("a command in flight failed when Stop began: %q, %v", out, err)
	}
	callHook = nil
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if _, err := Call("self", "{}"); err == nil {
		t.Fatal("a command after Stop succeeded")
	}
}
