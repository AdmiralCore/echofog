package chat

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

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
		"mailbox-refused": mailbox.ErrRefused,
		"unknown-queue":   mailbox.ErrUnknownQueue,
		"bad-pow":         mailbox.ErrPowInvalid,
		"no-answer":       fmt.Errorf("deposit: %w", mailbox.ErrNoAnswer),
	} {
		if got := ErrorClass(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
}
