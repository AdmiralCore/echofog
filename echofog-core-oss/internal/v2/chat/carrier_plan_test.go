package chat

import (
	"slices"
	"testing"
)

func TestThePlanOfASealedLetter(t *testing.T) {
	for _, c := range []struct {
		name string
		f    facts
		want []step
	}{
		{"nothing known: the race", facts{races: true}, []step{stepRace}},
		{"no race: the call", facts{}, []step{stepCall}},
		{"no race, whatever the mailbox holds", facts{boxed: true, behind: true, firstBoxed: true}, []step{stepCall}},
		{"in the mailbox: look after it and call apart", facts{races: true, boxed: true}, []step{stepKeepBoxed, stepCallBack}},
		{"in the mailbox, though behind", facts{races: true, boxed: true, behind: true}, []step{stepKeepBoxed, stepCallBack}},
		{"behind a first in the mailbox", facts{races: true, behind: true, firstBoxed: true}, []step{stepFollow}},
		{"behind a first that is nowhere", facts{races: true, behind: true}, []step{stepWait}},
		{"a request for the address", facts{recovery: true, races: true, boxed: true}, []step{stepAsk}},
		{"an own device, before all", facts{own: true, recovery: true, races: true, boxed: true}, []step{stepOwn}},
	} {
		if got := planWays(c.f); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestThePlanAfterAnUnansweredCall(t *testing.T) {
	for _, c := range []struct {
		name        string
		only, boxed bool
		want        step
	}{
		{"the mailbox takes it", false, false, stepDeposit},
		{"it lies there", false, true, stepKeepBoxed},
		{"for one device: later", true, false, stepRetry},
		{"for one device, whatever the mailbox holds", true, true, stepRetry},
	} {
		if got := planUnanswered(c.only, c.boxed); !slices.Equal(got, []step{c.want}) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
