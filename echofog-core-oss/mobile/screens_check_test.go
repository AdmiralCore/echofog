package mobile

import (
	"strings"
	"testing"
	"time"
)

// A check dials, and a dial of a named line passes the country policy. So the page may check only the
// line the user confirmed and the app keeps: with a line of its own choosing a script could send what
// it reads to a host of its choice, in the name the dial asks for, or join the app to its node.
func TestThePageChecksOnlyTheKeptEntry(t *testing.T) {
	host, line := entryHost(t)
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")

	// nothing is kept yet: no line is dialed
	if ok, err := page[bool](t, "CheckBootstrapNode", line); err == nil || ok {
		t.Fatalf("a line nobody confirmed was checked: %v, %v", ok, err)
	}
	var none [16]byte
	if _, joined := sessionWith(host, none, 2*time.Second); joined {
		t.Fatal("a check of a line nobody confirmed dialed it")
	}

	must[any](t, "AddBootstrapNode", line)
	if !must[bool](t, "CheckBootstrapNode", " "+line+"\n") {
		t.Fatal("the kept entry does not answer its check")
	}
	other := strings.Replace(line, "sni=cover.example", "sni=said.to.a.host.of.the.scripts.choice", 1)
	if ok, err := page[bool](t, "CheckBootstrapNode", other); err == nil || ok {
		t.Fatalf("a line that differs from the kept one was checked: %v, %v", ok, err)
	}
}
