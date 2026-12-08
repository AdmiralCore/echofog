package mobile

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"testing"
	"time"
)

// timedMailbox records how much of the fetch's time is left when the mailbox is asked.
type timedMailbox struct{ left chan time.Duration }

func (timedMailbox) WakeMailbox() {}

func (m timedMailbox) FetchMailbox(ctx context.Context) error {
	end, _ := ctx.Deadline()
	m.left <- time.Until(end)
	return nil
}

// A fetch has one time limit, and the dial of the entry node comes first. An entry node that does
// not answer must not use all of it: the mailbox may have other relays that do.
func TestASilentEntryNodeLeavesTheFetchItsTime(t *testing.T) {
	silent, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}) // reads nothing, answers nothing
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	mask, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	device := make([]byte, 32)
	if _, err := rand.Read(device); err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf("reality2-quic://127.0.0.1:%d?mask=%s&sni=cover.example&device=%s",
		silent.LocalAddr().(*net.UDPAddr).Port, hex.EncodeToString(mask.PublicKey().Bytes()), hex.EncodeToString(device))

	restore := farOff(time.Hour, time.Hour)
	defer restore()
	settle := fetchSettle
	fetchSettle = 0
	defer func() { fetchSettle = settle }()
	box := mailboxOf
	left := make(chan time.Duration, 1)
	mailboxOf = func(*instance) mailboxes { return timedMailbox{left} }
	defer func() { mailboxOf = box }()
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, `,"background":"suspended"`)
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)

	const limit = 4 * time.Second // longer than a dial of a silent node takes to give up
	if err := FetchOnce(int(limit / time.Second)); err != nil {
		t.Fatalf("FetchOnce: %v", err)
	}
	if got := <-left; got < limit/4 {
		t.Fatalf("the mailbox got %v of the fetch's %v", got.Round(100*time.Millisecond), limit)
	}
}

// A named command takes one JSON object. What follows it would be read by nobody and refused by
// nobody.
func TestACommandTakesOneObjectAndNothingAfterIt(t *testing.T) {
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	for _, args := range []string{`{} {}`, `{} x`, `{}]`, `{}{"node":"x"}`} {
		if _, err := Call("self", args); err == nil {
			t.Errorf("self took %q", args)
		}
	}
	if _, err := Call("self", " {} \n\t "); err != nil {
		t.Errorf("white space around the object: %v", err)
	}
}
