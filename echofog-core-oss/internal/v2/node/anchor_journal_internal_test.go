package node

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// Tries of one anchor made at once meet different things in turn: the journal has one line when the
// anchor is lost and one when it answers again, however the reasons alternate in between.
func TestAnAnchorLostAndBackIsOneLineEach(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	r := &Runtime{log: slog.New(slog.NewTextHandler(&out, nil))}
	device := [32]byte{7}
	for range 20 {
		r.noteAnchorDial(device, errors.New("a stream was reset"))
		r.noteAnchorDial(device, errCarrierDial)
		r.noteAnchorDial(device, context.DeadlineExceeded)
	}
	r.noteAnchorDial(device, nil)
	r.noteAnchorDial(device, nil)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d lines, want one for the loss and one for the return:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], "reason=failed ok=false") {
		t.Errorf("the loss: %s", lines[0])
	}
	if !strings.Contains(lines[1], "reason=timeout ok=true") {
		t.Errorf("the return names what the last try met: %s", lines[1])
	}
}
