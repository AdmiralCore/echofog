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

// The card of a link used as the entry expires within a week, and then the line no longer reads. It
// must not vanish from the screen: the user could neither see why the app stays offline nor remove it.
func TestAKeptEntryThatNoLongerReadsStaysOnTheScreen(t *testing.T) {
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	const old = "echofog://join?v=2&card=a-card-that-no-longer-reads"
	if err := cur.keepEntry(old); err != nil {
		t.Fatal(err)
	}
	st := must[bootstrapView](t, "GetBootstrapNodes")
	if len(st.Custom) != 1 || st.Custom[0].Link != old || st.Custom[0].Connected || st.Custom[0].Kind != "card" {
		t.Fatalf("the kept entry = %+v", st.Custom)
	}
	must[any](t, "RemoveBootstrapNode", "another line")
	if st := must[bootstrapView](t, "GetBootstrapNodes"); len(st.Custom) != 1 {
		t.Fatal("the removal of another line removed the kept one")
	}
	must[any](t, "RemoveBootstrapNode", old)
	if st := must[bootstrapView](t, "GetBootstrapNodes"); len(st.Custom) != 0 {
		t.Fatalf("after the removal: %+v", st.Custom)
	}
}
