package bootstrap_test

import (
	"bytes"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
)

// A saved entry that cannot be used says why in the journal: its place in the saved list and a
// reason class, never the line, the host, the masking key or the device ID.
func TestUnusableSavedEntryNamesItsReasonOnly(t *testing.T) {
	cases := []struct {
		name, line, reason string
	}{
		{"bad mask", "noise3://192.0.2.20:4430?mask=beef", "bad-mask"},
		{"no sni", "reality2-tcp://192.0.2.21:443?mask=" + hexM, "sni-required"},
		{"unknown suite", "secretsuite://192.0.2.22:443?mask=" + hexM, "unknown-suite"},
		{"no port", "noise3://192.0.2.23?mask=" + hexM, "bad-address"},
		{"bad device", "noise3://192.0.2.24:443?mask=" + hexM + "&device=beef", "bad-device"},
		{"unreadable link", "echofog://join?v=2&card=SECRETCARD", "bad-link"},
		{"two records", listA + "\n" + listB, "more-than-one"},
		{"no record", "# 192.0.2.25", "no-record"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			bootstrap.OpenManager(bootstrap.ManagerConfig{
				Custom: []string{listA, tc.line}, Now: func() time.Time { return testNow },
				Log: slog.New(slog.NewTextHandler(&buf, nil)),
			})
			out := buf.String()
			if !strings.Contains(out, "reason="+tc.reason) || !strings.Contains(out, "entry=2") {
				t.Fatalf("want entry=2 reason=%s, got: %s", tc.reason, out)
			}
			for _, secret := range []string{"192.0.2.", hexM, hexA, "beef", "secretsuite", "SECRETCARD"} {
				if strings.Contains(out, secret) {
					t.Fatalf("the journal carries %q: %s", secret, out)
				}
			}
		})
	}
}

// savingManager keeps what the manager asked to persist.
func savingManager(saved *[]string, custom ...string) *bootstrap.Manager {
	return bootstrap.OpenManager(bootstrap.ManagerConfig{
		Custom: custom, Now: func() time.Time { return testNow },
		SaveCustom: func(lines []string) error { *saved = slices.Clone(lines); return nil },
	})
}

const deadLine = "reality2-tcp://192.0.2.30:443?mask=" + hexM // no sni: not usable by this build

// Adding or removing an entry must not erase from disk a saved line this build cannot use.
func TestSavingKeepsUnusableEntries(t *testing.T) {
	var saved []string
	m := savingManager(&saved, listA, deadLine)

	if _, err := m.AddCustom(listB); err != nil {
		t.Fatal(err)
	}
	if want := []string{listA, listB, deadLine}; !slices.Equal(saved, want) {
		t.Fatalf("after add: saved %q, want %q", saved, want)
	}
	if err := m.RemoveCustom(listA); err != nil {
		t.Fatal(err)
	}
	if want := []string{listB, deadLine}; !slices.Equal(saved, want) {
		t.Fatalf("after remove: saved %q, want %q", saved, want)
	}
}

// An unusable entry is listed as disabled, is never dialed, and the user can still remove it.
func TestUnusableEntryIsListedDisabledAndRemovable(t *testing.T) {
	var saved []string
	m := savingManager(&saved, listA, deadLine)

	got := m.Custom()
	if len(got) != 2 || !got[0].Enabled || got[1].Enabled || got[1].Entry.Line != deadLine {
		t.Fatalf("custom %+v, want the usable entry and then the disabled one", got)
	}
	if es := m.Entries(); len(es) != 1 || es[0].Line != listA {
		t.Fatalf("dialed %+v, want only the usable entry", es)
	}
	if err := m.RemoveCustom(deadLine); err != nil {
		t.Fatal(err)
	}
	if want := []string{listA}; !slices.Equal(saved, want) || len(m.Custom()) != 1 {
		t.Fatalf("saved %q custom %d, want the unusable entry gone", saved, len(m.Custom()))
	}
}

// Entries over the limit are disabled, not forgotten at the next save.
func TestSavingKeepsEntriesOverTheLimit(t *testing.T) {
	var lines []string
	for i := range 34 {
		lines = append(lines, "noise3://192.0.2.40:"+strconv.Itoa(5000+i)+"?mask="+hexM)
	}
	var saved []string
	m := savingManager(&saved, lines...)
	if len(m.Entries()) != 32 {
		t.Fatalf("dialed %d, want 32", len(m.Entries()))
	}
	if err := m.RemoveCustom(lines[0]); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(saved, lines[1:]) {
		t.Fatalf("saved %d lines, want the %d that were not removed", len(saved), len(lines)-1)
	}
}
