package chat

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
)

type lines struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestTheJournalLineNamesThingsByEightHexDigits(t *testing.T) {
	out := &lines{}
	full := bytes.Repeat([]byte{0xab, 0xcd}, 16)
	if got := ShortID(full); got != "abcdabcd" {
		t.Fatalf("ShortID = %q", got)
	}
	Journal(slog.New(slog.NewTextHandler(out, nil)), "out", "state", "queued", "msg", ShortID(full))
	for _, want := range []string{"level=INFO", `msg="delivery: out"`, "state=queued", "msg=abcdabcd"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("no %q in %q", want, out.String())
		}
	}
}

func TestADepositIsWrittenWithoutContentOrWholeKeys(t *testing.T) {
	w := newWorld(t)
	out := &lines{}
	w.tune = func(sc *ServiceConfig) { sc.Log = slog.New(slog.NewTextHandler(out, nil)) }
	a, b := w.newPeer(), w.newPeer()
	w.mu.Lock()
	w.down[b.self.Device] = true
	w.mu.Unlock()
	id := w.send(a, b, "a very private sentence")
	w.pass(a, 5*time.Second)
	eventually(t, "the letter is in the mailbox", func() bool { return status(a, id) == StateMailbox })
	a.svc.Wait()
	got := out.String()
	var deposited string
	for _, l := range strings.Split(got, "\n") {
		if strings.Contains(l, "reason=deposited") && strings.Contains(l, "msg="+hex.EncodeToString(id[:4])) {
			deposited = l
		}
	}
	for _, want := range []string{`msg="delivery: out"`, "state=mailbox", "path=mailbox", "kind=message", "to=" + hex.EncodeToString(b.self.Node[:4])} {
		if !strings.Contains(deposited, want) {
			t.Fatalf("the deposit line %q has no %q; journal:\n%s", deposited, want, got)
		}
	}
	for name, secret := range map[string]string{
		"the text":              "a very private sentence",
		"the whole message ID":  hex.EncodeToString(id[:]),
		"the whole account ID":  hex.EncodeToString(b.self.Node[:]),
		"the whole device ID":   hex.EncodeToString(b.self.Device[:]),
		"the sender's whole ID": hex.EncodeToString(a.self.Node[:]),
	} {
		if strings.Contains(got, secret) {
			t.Fatalf("the journal holds %s:\n%s", name, got)
		}
	}
}

func TestAFailedLetterIsWrittenWithTheReasonItFailedFor(t *testing.T) {
	w := newWorld(t)
	out := &lines{}
	w.tune = func(sc *ServiceConfig) { sc.Log = slog.New(slog.NewTextHandler(out, nil)) }
	a, b := w.newPeer(), w.newPeer()
	w.mu.Lock()
	w.down[b.self.Device] = true
	w.mailDown = true
	w.mu.Unlock()
	id := w.send(a, b, "never arrives")
	w.tick(a)
	w.clock.Add(7*24*time.Hour + time.Minute)
	w.tick(a)
	a.svc.Wait()
	var failed string
	for _, l := range strings.Split(out.String(), "\n") {
		if strings.Contains(l, "state=failed") && strings.Contains(l, "msg="+hex.EncodeToString(id[:4])) {
			failed = l
		}
	}
	if !strings.Contains(failed+" ", "reason=expired ") {
		t.Fatalf("the line of an expired letter %q; journal:\n%s", failed, out.String())
	}
}

func TestAMailboxThatRefusesAndOneThatIsSilentAreToldApart(t *testing.T) {
	for want, err := range map[string]error{
		"refused-by-anchor": mailbox.ErrRefused,
		"unknown-queue":     mailbox.ErrUnknownQueue,
		"bad-pow":           mailbox.ErrPowInvalid,
		"no-answer":         fmt.Errorf("deposit: %w", mailbox.ErrNoAnswer),
	} {
		if got := ErrorClass(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
}

// A deposit that fails before or at the relays names which of them it was: with every one of these a
// bare "error" the journal of a run could not tell why not one letter lay down.
func TestADepositThatFailsNamesItsClass(t *testing.T) {
	m, f, _, c := newMail(t)
	to := target(7, c.Now().Add(time.Hour))
	hs, via := m.HS, m.Via
	class := func(what, want string) {
		t.Helper()
		err := m.DepositTo(context.Background(), to, []byte("e"))
		if got := ErrorClass(heldBy(err)); got != want {
			t.Errorf("%s: %v is %q, want %q", what, err, got, want)
		}
	}
	m.HS = func([32]byte, []byte) ([]byte, error) { return nil, errors.New("no card") }
	class("no key of the relay", "anchor-unknown")
	m.HS, m.Via = hs, func() [][32]byte { return nil }
	class("no forwarding relay", "no-relays")
	m.Via = via
	both := func(st uint32, err error) {
		for _, v := range [][32]byte{{1}, {2}} {
			f.status[v], f.err[v] = st, err
		}
	}
	both(0, errors.New("node: open service 4: nothing there"))
	class("a relay that is not reached", "dial")
	both(mailbox.StatusRelayUnreachable, nil)
	class("a mailbox relay F does not reach", "dial")
	both(mailbox.StatusRefused, nil)
	class("refused", "refused-by-anchor")
	both(0, &mailbox.RemoteError{Code: uint32(frame.CodeRefused)})
	class("refused as an error", "refused-by-anchor")
	both(mailbox.StatusFull, nil)
	class("a full queue", "quota")
	both(0, &mailbox.RemoteError{Code: uint32(frame.CodeOverloaded)})
	class("an overloaded relay", "quota")
}

// The line of a refused deposit says in words of our own why, and nothing the error itself holds.
func TestTheLineOfARefusedDepositSaysWhy(t *testing.T) {
	out := &lines{}
	s := &Service{cfg: ServiceConfig{Log: slog.New(slog.NewTextHandler(out, nil))}}
	_ = s.dlDeposit(&item{}, fmt.Errorf("%w: secret-address 10.1.2.3", ErrAnchorUnknown))
	if got := out.String(); !strings.Contains(got, `reason=anchor-unknown why="no key of the mailbox relay"`) || strings.Contains(got, "10.1.2.3") {
		t.Fatalf("%s", got)
	}
}
