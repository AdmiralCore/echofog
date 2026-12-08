package mobile

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// These tests put the keeper's poll an hour off: what they see happen, an event made happen.

// farOff sets the pauses for a test and gives back what restores them. It is called before Start and
// the returned function after Stop, so that no keeper reads them while they change.
func farOff(watch, first time.Duration) (restore func()) {
	oldWatch, oldFirst := keeperWatch, keeperFirst
	keeperWatch, keeperFirst = watch, first
	return func() { keeperWatch, keeperFirst = oldWatch, oldFirst }
}

// watching makes the keeper say when it begins to wait for the end of a session; restore after Stop.
func watching() (began <-chan struct{}, restore func()) {
	old := keeperWatches
	ch := make(chan struct{}, 32)
	keeperWatches = func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return ch, func() { keeperWatches = old }
}

// joinedPhone starts a node that joined the host by its line, holds a session with it and has a
// keeper that waits for that session's end.
func joinedPhone(t *testing.T, host *instance, line string, began <-chan struct{}) (sid [16]byte) {
	t.Helper()
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	call(t, "set_country", `{"country":"de"}`)
	if joined := call(t, "entry_join", `{"entry":`+quote(line)+`}`)["joined"]; joined != true {
		t.Fatalf("joined = %v", joined)
	}
	var none [16]byte
	sid, ok := sessionWith(host, none, 20*time.Second)
	if !ok {
		t.Fatal("no session to lose")
	}
	select {
	case <-began:
	case <-time.After(20 * time.Second):
		t.Fatal("the keeper does not wait for the end of the session")
	}
	return sid
}

// startUpDone waits until the start-up work of the node over its session with the host is over: the
// DHT's self-lookup begins as soon as the table has the host, and dials it again when it finds the
// session ended. A session that is lost while it still runs is a race of the test with that lookup,
// not a redial of the keeper or of the network's return.
func startUpDone(t *testing.T) {
	t.Helper()
	tableBy := time.Now().Add(3 * time.Second)
	for time.Now().Before(tableBy) {
		if tbl := cur.rt.RoutingTable(); tbl != nil && tbl.Len() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	const quiet = 300 * time.Millisecond
	end := time.Now().Add(10 * time.Second)
	var quietSince time.Time
	for time.Now().Before(end) {
		busy := false
		for _, s := range cur.rt.Status().Sessions {
			busy = busy || s.StreamsLocal > 0 || s.StreamsPeer > 0
		}
		switch {
		case busy:
			quietSince = time.Time{}
		case quietSince.IsZero():
			quietSince = time.Now()
		case time.Since(quietSince) >= quiet:
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the node did not settle after its start-up")
}

// loseSession ends the session with the host, as a network that went away does in the end.
func loseSession(t *testing.T, host *instance) {
	t.Helper()
	startUpDone(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, sess, err := cur.rt.Session(ctx, node.DeviceID(host.device.ID()), node.DialOpt{})
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()
}

// quietMailbox stands for the mailbox, which would otherwise dial its relay by itself and hide
// whether the keeper did anything.
type quietMailbox struct{}

func (quietMailbox) WakeMailbox()                       {}
func (quietMailbox) FetchMailbox(context.Context) error { return nil }

func TestTheEndOfTheEntrySessionWakesTheKeeper(t *testing.T) {
	restore := farOff(time.Hour, keeperFirst)
	defer restore()
	began, unwatch := watching()
	defer unwatch()
	host, line := entryHost(t)
	lost := joinedPhone(t, host, line, began)
	defer func() { _ = Stop() }() // before restore

	loseSession(t, host)
	if _, ok := sessionWith(host, lost, 20*time.Second); !ok {
		t.Fatal("the keeper did not notice that the session with the entry node ended")
	}
}

// After a session that did not last, the keeper waits before it dials again; a change of the network
// ends the wait.
func TestAChangeOfTheNetworkWakesTheKeeper(t *testing.T) {
	restore := farOff(time.Hour, time.Hour)
	defer restore()
	box := mailboxOf
	mailboxOf = func(*instance) mailboxes { return quietMailbox{} }
	defer func() { mailboxOf = box }()
	began, unwatch := watching()
	defer unwatch()
	host, line := entryHost(t)
	lost := joinedPhone(t, host, line, began)
	defer func() { _ = Stop() }()

	loseSession(t, host)
	if _, ok := sessionWith(host, lost, 2*time.Second); ok {
		t.Fatal("a session that did not last was dialed again at once: a node that drops every session would be dialed without pause")
	}
	if err := NetworkChanged(); err != nil {
		t.Logf("NetworkChanged: %v", err) // what matters is the wake
	}
	if _, ok := sessionWith(host, lost, 20*time.Second); !ok {
		t.Fatal("a change of the network did not wake the keeper")
	}
}

// The runtime keeps an ended session in its table until it sweeps or replaces it. Such a session is
// no way to the entry node: the screen must not say connected, and a fetch must dial again.
func TestAnEndedSessionIsNoSession(t *testing.T) {
	restore := farOff(time.Hour, keeperFirst)
	defer restore()
	settle := fetchSettle
	fetchSettle = 0
	defer func() { fetchSettle = settle }()
	began, unwatch := watching()
	defer unwatch()
	host, line := entryHost(t)
	lost := joinedPhone(t, host, line, began)
	defer func() { _ = Stop() }()

	loseSessionWhileSuspended(t, host)
	if st := must[bootstrapView](t, "GetBootstrapNodes"); len(st.Custom) != 1 || st.Custom[0].Connected {
		t.Fatalf("an ended session shows as connected: %+v", st.Custom)
	}
	if err := FetchOnce(20); err != nil {
		t.Fatalf("FetchOnce: %v", err)
	}
	if _, ok := sessionWith(host, lost, time.Second); !ok {
		t.Fatal("the fetch took the ended session for a way to the entry node and did not dial")
	}
}

// loseSessionWhileSuspended ends the session while the node may not dial, so that nothing dials again
// before the test looks.
func loseSessionWhileSuspended(t *testing.T, host *instance) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, sess, err := cur.rt.Session(ctx, node.DeviceID(host.device.ID()), node.DialOpt{})
	if err != nil {
		t.Fatal(err)
	}
	if err := Background("suspended"); err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()
	<-sess.Done()
}

// The DHT of a phone asks over the sessions it has and dials nobody: a lookup that comes after the
// session with the entry node was lost must not open a session beside the keeper, which waits (the
// start-up lookup and the refreshes did, NR-KEEPER-1).
func TestTheDHTOfAPhoneDoesNotDialBesideTheKeeper(t *testing.T) {
	restore := farOff(time.Hour, time.Hour)
	defer restore()
	box := mailboxOf
	mailboxOf = func(*instance) mailboxes { return quietMailbox{} }
	defer func() { mailboxOf = box }()
	began, unwatch := watching()
	defer unwatch()
	host, line := entryHost(t)
	lost := joinedPhone(t, host, line, began)
	defer func() { _ = Stop() }()

	loseSession(t, host)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var target [32]byte
	target[0] = 1
	_ = cur.rt.DHT().Lookup(ctx, target) // what a refresh does
	if _, ok := sessionWith(host, lost, 2*time.Second); ok {
		t.Fatal("a lookup of the DHT dialed the host: only the keeper dials on a phone")
	}
}
