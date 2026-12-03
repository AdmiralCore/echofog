package node

import (
	"testing"
	"time"
)

// A node can have several live sessions at the relay: the one of a device that was lost, which is
// kept until its time runs out, and the one of the same account restored from the phrase. A circuit
// goes to the session that can be written to, in whatever order the table lists them; the old one
// took the circuit before, and the contact's letter was refused as "unavailable" for the half minute
// the lost session stayed.
func TestACircuitGoesToTheSessionThatCanBeWrittenTo(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	stale := targetCand{paths: 0, active: now.Add(-20 * time.Second)}
	fresh := targetCand{paths: 1, active: now}
	older := targetCand{paths: 1, active: now.Add(-5 * time.Second)}
	idle := targetCand{paths: 0, active: now.Add(-time.Minute)}
	for name, tc := range map[string]struct {
		in   []targetCand
		want targetCand
	}{
		"one":                          {[]targetCand{fresh}, fresh},
		"a path before none":           {[]targetCand{stale, fresh}, fresh},
		"a path before none, reversed": {[]targetCand{fresh, stale}, fresh},
		"a path before none, though the one without was heard from later": {
			[]targetCand{{paths: 0, active: now.Add(time.Second)}, older}, older},
		"two with paths: the later heard":            {[]targetCand{older, fresh}, fresh},
		"two with paths: the later heard, reversed":  {[]targetCand{fresh, older}, fresh},
		"none with paths: the later heard":           {[]targetCand{idle, stale}, stale},
		"none with paths: the later heard, reversed": {[]targetCand{stale, idle}, stale},
		"three in a bad order":                       {[]targetCand{stale, idle, fresh}, fresh},
	} {
		got := tc.in[pickTarget(tc.in)]
		if got != tc.want {
			t.Errorf("%s: picked %+v, want %+v", name, got, tc.want)
		}
	}
}
