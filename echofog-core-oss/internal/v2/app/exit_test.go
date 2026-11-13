package app_test

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// fakeExitHost is the part of the runtime that runs an exit, without a network.
type fakeExitHost struct {
	mu       sync.Mutex
	enabled  bool
	opts     node.ExitOptions
	status   node.ExitStatus
	rechecks int
}

func (h *fakeExitHost) EnableExit(o node.ExitOptions) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.enabled, h.opts = true, o
	return nil
}

func (h *fakeExitHost) DisableExit() {
	h.mu.Lock()
	h.enabled = false
	h.mu.Unlock()
}

func (h *fakeExitHost) RecheckExit() {
	h.mu.Lock()
	h.rechecks++
	h.mu.Unlock()
}

func (h *fakeExitHost) ExitStatus() node.ExitStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.status
	st.Enabled = h.enabled
	return st
}

func (h *fakeExitHost) options() node.ExitOptions {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.opts
}

func (h *fakeExitHost) setStatus(st node.ExitStatus) {
	h.mu.Lock()
	h.status = st
	h.mu.Unlock()
}

// epochWatchKV reports the first write of the exit access generation, the point where a revoke
// makes every older link dead.
type epochWatchKV struct {
	*memKV
	written chan struct{}
	once    sync.Once
}

func newEpochWatchKV() *epochWatchKV {
	return &epochWatchKV{memKV: newKV(), written: make(chan struct{})}
}

func (k *epochWatchKV) Put(key, v []byte) error {
	if string(key) == "exit/epoch" {
		k.once.Do(func() { close(k.written) })
	}
	return k.memKV.Put(key, v)
}

// blockingExitHost holds an EnableExit in progress until the generation moves (or the test gives
// up), so two calls of the app cannot pass each other unseen.
type blockingExitHost struct {
	*fakeExitHost
	written    chan struct{}
	started    chan struct{}
	startOnce  sync.Once
	mu         sync.Mutex
	lastEnable []byte
}

func (h *blockingExitHost) EnableExit(o node.ExitOptions) error {
	h.mu.Lock()
	h.lastEnable = append([]byte(nil), o.Epoch...)
	h.mu.Unlock()
	h.startOnce.Do(func() { close(h.started) })
	select {
	case <-h.written:
	case <-time.After(200 * time.Millisecond):
	}
	return h.fakeExitHost.EnableExit(o)
}

func (h *blockingExitHost) enableEpoch() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]byte(nil), h.lastEnable...)
}

// A server that comes up while the owner turns the sharing off must not run on the generation the
// revoke has just replaced: otherwise the old link keeps working and the new link the card hands
// out is refused. The link the enable hands out must name the generation the server actually runs.
func TestEnablingAndTurningOffTheExitKeepOneGeneration(t *testing.T) {
	kv := newEpochWatchKV()
	h := &blockingExitHost{fakeExitHost: &fakeExitHost{}, written: kv.written, started: make(chan struct{})}
	r := newRig(t, app.ModePublic)
	a, err := app.New(app.Config{Runtime: r.rt, Links: r.ln, Store: kv, Clock: clock{}, Self: nid(1), ExitHost: h})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	enabled := make(chan error, 1)
	go func() {
		_, err := a.ExitEnable(ctx, app.ExitSettings{})
		enabled <- err
	}()
	<-h.started
	disabled := make(chan error, 1)
	go func() { disabled <- a.ExitDisable() }()
	if err := <-enabled; err != nil {
		t.Fatalf("ExitEnable: %v", err)
	}
	// The link is built inside ExitEnable; read it before the next call can overwrite it.
	linkEpoch := append([]byte(nil), r.ln.contactEpoch...)
	if err := <-disabled; err != nil {
		t.Fatalf("ExitDisable: %v", err)
	}
	run := h.enableEpoch()
	if !bytes.Equal(linkEpoch, run) {
		t.Fatalf("the enable handed out a link of generation %x while it started the exit on %x", linkEpoch, run)
	}
	if !a.ExitStatus().Enabled {
		return // the owner turned the sharing off last: nothing runs and no link is handed out
	}
	cur, err := kv.Get([]byte("exit/epoch"))
	if errors.Is(err, store.ErrNotFound) {
		cur = nil
	} else if err != nil {
		t.Fatalf("read the generation: %v", err)
	}
	if !bytes.Equal(run, cur) {
		t.Fatalf("the exit runs on generation %x while the current one is %x: the old link works and the new one is refused", run, cur)
	}
}

func newExitHostRig(t *testing.T) (*app.App, *fakeExitHost) {
	t.Helper()
	r := newRig(t, app.ModePublic)
	h := &fakeExitHost{}
	a, err := app.New(app.Config{Runtime: r.rt, Links: r.ln, Store: r.kv, Clock: clock{}, Self: nid(1), ExitHost: h})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return a, h
}

// The open access is a privilege of a running exit: with the exit off there is nothing to open.
func TestTheOpenWindowNeedsTheExitOn(t *testing.T) {
	a, _ := newExitHostRig(t)
	if _, err := a.ExitAllowAny(context.Background(), time.Minute); !errors.Is(err, app.ErrExitNotOn) {
		t.Fatalf("ExitAllowAny with the exit off = %v, want ErrExitNotOn", err)
	}
}

// Turning the exit off takes the open window back, and turning it on again must not bring the old
// window with it: the owner opens it each time on purpose.
func TestTurningTheExitOffTakesTheOpenWindowBack(t *testing.T) {
	a, h := newExitHostRig(t)
	ctx := context.Background()
	if _, err := a.ExitEnable(ctx, app.ExitSettings{}); err != nil {
		t.Fatalf("ExitEnable: %v", err)
	}
	open, err := a.ExitAllowAny(ctx, time.Minute)
	if err != nil || open.Until == 0 {
		t.Fatalf("ExitAllowAny = %+v, %v", open, err)
	}
	if err := a.ExitDisable(); err != nil {
		t.Fatalf("ExitDisable: %v", err)
	}
	if _, err := a.ExitEnable(ctx, app.ExitSettings{}); err != nil {
		t.Fatalf("ExitEnable again: %v", err)
	}
	if got := a.ExitStatus().AnyUntil; got != 0 {
		t.Fatalf("the open window came back after a restart of the exit: until %d", got)
	}
	o := h.options()
	if o.Admit == nil || o.Admit(nid(2), netip.AddrPort{}) {
		t.Fatal("the exit admits a stranger after the window was taken back")
	}
}

// A client that came through the open window has no label and is marked as one that came by the
// link; once the owner confirms the same identity it gets its label and the mark goes away.
func TestAClientOfTheOpenWindowIsMarkedByLink(t *testing.T) {
	a, h := newExitHostRig(t)
	ctx := context.Background()
	if _, err := a.ExitEnable(ctx, app.ExitSettings{}); err != nil {
		t.Fatalf("ExitEnable: %v", err)
	}
	h.setStatus(node.ExitStatus{Enabled: true, Clients: []node.ExitClient{{Node: xid(2), Streams: 1}}})
	st := a.ExitStatus()
	if len(st.Clients) != 1 {
		t.Fatalf("status %+v", st)
	}
	if !st.Clients[0].ByLink || st.Clients[0].Label != "" {
		t.Fatalf("a client nobody confirmed is not marked by link: %+v", st.Clients[0])
	}
	o := h.options()
	if o.Refused == nil {
		t.Fatal("the exit does not report a refused client")
	}
	o.Refused(xid(2), netip.AddrPort{})
	if err := a.ExitApprove(xhex(2), "B"); err != nil {
		t.Fatalf("ExitApprove: %v", err)
	}
	st = a.ExitStatus()
	if len(st.Clients) != 1 || st.Clients[0].ByLink || st.Clients[0].Label != "B" {
		t.Fatalf("a confirmed client still reads as one by link: %+v", st.Clients)
	}
}
