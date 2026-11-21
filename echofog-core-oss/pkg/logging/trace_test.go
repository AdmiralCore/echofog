package logging

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// SEC-REST-1: what the log keeps of a person on the device.

const (
	longGroup  = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" // a group ID, 32 bytes in hex
	longDevice = "FEDCBA9876543210FEDCBA9876543210FEDCBA9876543210FEDCBA9876543210" // a device key, upper case
)

func TestRecorder_ShortensLongIDs(t *testing.T) {
	r := newRecorder(100, "", 0, slog.LevelDebug)
	handle(r, slog.LevelInfo, "joined group "+longGroup,
		slog.String("device", longDevice),
		slog.String("peer", "ab12cd34ef"),
		slog.String("sum", "deadbeefcafe0011"), // 16 hex: short enough to stay
	)
	dump := r.Dump()
	for _, full := range []string{longGroup, longDevice} {
		if strings.Contains(dump, full) {
			t.Errorf("a full ID stayed in the log:\n%s", dump)
		}
	}
	if !strings.Contains(dump, "01234567…") || !strings.Contains(dump, "FEDCBA98…") {
		t.Errorf("an ID should keep its first 8 characters:\n%s", dump)
	}
	if !strings.Contains(dump, "ab12cd34ef") || !strings.Contains(dump, "deadbeefcafe0011") {
		t.Errorf("a short identifier was cut:\n%s", dump)
	}
}

func TestRecorder_HidesProfileName(t *testing.T) {
	r := newRecorder(100, "", 0, slog.LevelDebug)
	handle(r, slog.LevelInfo, "Login failed", slog.String("profile", "Marta-private"))
	if dump := r.Dump(); strings.Contains(dump, "Marta-private") {
		t.Errorf("the profile name is in the log:\n%s", dump)
	}
}

// The console (stderr) gets the same masking as the file: a terminal can be scrolled back or redirected to a file.
func TestConsole_MasksLikeTheFile(t *testing.T) {
	var buf bytes.Buffer
	h := newConsole(&buf, slog.LevelDebug)
	rec := slog.NewRecord(time.Now(), slog.LevelInfo, "dial 203.0.113.7:4001 for "+longGroup, 0)
	rec.AddAttrs(slog.String("addr", "198.51.100.9:443"), slog.String("profile", "Marta-private"),
		slog.String("password", "hunter2"), slog.String("device", longDevice))
	if err := h.Handle(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, leak := range []string{"203.0.113.7", "198.51.100.9", "Marta-private", "hunter2", longGroup, longDevice} {
		if strings.Contains(out, leak) {
			t.Errorf("the console line keeps %q:\n%s", leak, out)
		}
	}
	if !strings.Contains(out, "[ip]:4001") || !strings.Contains(out, "01234567…") {
		t.Errorf("the console line lost what is safe to keep:\n%s", out)
	}
}

func TestScrub(t *testing.T) {
	in := "panic: dial 198.51.100.4:443 group=" + longGroup + " at 12:01:02"
	out := Scrub(in)
	if strings.Contains(out, "198.51.100.4") || strings.Contains(out, longGroup) {
		t.Errorf("Scrub kept a trace: %s", out)
	}
	if !strings.Contains(out, "[ip]:443") || !strings.Contains(out, "12:01:02") {
		t.Errorf("Scrub broke the rest: %s", out)
	}
}

// The live view of the window (an Extra handler) gets the line scrubbed like the file.
func TestExtraHandlersGetScrubbedLines(t *testing.T) {
	var buf bytes.Buffer
	extra := slog.NewTextHandler(&buf, nil)
	h := scrubbed{extra}.WithAttrs([]slog.Attr{slog.String("profile", "Marta-private")})
	rec := slog.NewRecord(time.Now(), slog.LevelInfo, "peer 203.0.113.7 in "+longGroup, 0)
	rec.AddAttrs(slog.String("device", longDevice))
	_ = h.Handle(context.Background(), rec)
	for _, leak := range []string{"203.0.113.7", "Marta-private", longGroup, longDevice} {
		if strings.Contains(buf.String(), leak) {
			t.Errorf("the live line keeps %q: %s", leak, buf.String())
		}
	}
}
