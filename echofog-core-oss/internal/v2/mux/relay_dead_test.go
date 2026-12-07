package mux

import (
	"testing"
	"time"
)

// A slow relay is not a dead one: a path of a call through a relay is dead only after two PINGs in a
// row without an answer, and anything that comes on it starts the count again.
func TestRelayCallDeadNeedsTwoUnansweredPings(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	ago := func(ms int) time.Time { return now.Add(-time.Duration(ms) * time.Millisecond) }
	quiet := ago(5000)
	for _, c := range []struct {
		name string
		sent []time.Time
		last time.Time
		want bool
	}{
		{"one PING late", []time.Time{ago(1500)}, quiet, false},
		{"the second PING only just sent", []time.Time{ago(1100), ago(100)}, quiet, false},
		{"two PINGs unanswered", []time.Time{ago(1100), ago(700)}, quiet, true},
		{"two PINGs, the order they are listed in does not matter", []time.Time{ago(700), ago(1100)}, quiet, true},
		{"something came after the first PING", []time.Time{ago(1100), ago(700)}, ago(900), false},
		{"something came after both", []time.Time{ago(1600), ago(1200)}, ago(100), false},
	} {
		if got := relayCallDead(c.sent, c.last, now, time.Second); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
