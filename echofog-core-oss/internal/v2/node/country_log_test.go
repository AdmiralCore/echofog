package node

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// COUNTRY-FIX-1: the journal says which country was decided and by what, otherwise a country the
// user set cannot be told from one the node found.
func TestCountryEventIsLoggedWithTheCodeAndTheSource(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	sink := logSink{log: slog.New(slog.NewTextHandler(&buf, nil))}
	sink.Emit(Event{Kind: EventCountryChanged, Message: "country decided", Country: "UA", CountrySource: CountrySet})
	sink.Emit(Event{Kind: EventCountryChanged, Message: "country is not known", CountrySource: CountryUnknown})
	sink.Emit(Event{Kind: EventNarrowPath, Message: "narrow"})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines: %q", lines)
	}
	if !strings.Contains(lines[0], "cc=UA") || !strings.Contains(lines[0], "source=set") {
		t.Fatalf("decided line: %s", lines[0])
	}
	if !strings.Contains(lines[1], "country is not known") || !strings.Contains(lines[1], "source=unknown") || strings.Contains(lines[1], "cc=") {
		t.Fatalf("not-known line: %s", lines[1])
	}
	if strings.Contains(lines[2], "cc=") || strings.Contains(lines[2], "source=") {
		t.Fatalf("another event carries a country: %s", lines[2])
	}
}
