package node

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/relay"
)

// A pass reaches a node a moment before the relay has its rendezvous ID: a dial by a fresh one that
// is refused "unavailable" is asked again, three times at most.
func TestADialByAFreshPassIsAskedAgain(t *testing.T) {
	t.Parallel()
	unavailable := error(&relay.RefusedError{Reason: relay.ReasonUnavailable})
	limit := error(&relay.RefusedError{Reason: relay.ReasonLimit})
	other := errors.New("no relay")
	all := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}
	for _, tc := range []struct {
		name    string
		fresh   bool
		answers []error // of the attempts in order; the last one repeats
		pauses  []time.Duration
		want    error
	}{
		{"refused once, then taken", true, []error{unavailable, nil}, all[:1], nil},
		{"refused every time", true, []error{unavailable}, all, unavailable},
		{"an old pass", false, []error{unavailable, nil}, nil, unavailable},
		{"over a limit", true, []error{limit, nil}, nil, limit},
		{"another failure", true, []error{other, nil}, nil, other},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pauses []time.Duration
			wait := func(_ context.Context, d time.Duration) bool { pauses = append(pauses, d); return true }
			tries := 0
			got, err := askAgain(context.Background(), tc.fresh, wait, func() (int, error) {
				err := tc.answers[min(tries, len(tc.answers)-1)]
				tries++
				return tries, err
			})
			if !errors.Is(err, tc.want) || !slices.Equal(pauses, tc.pauses) || got != len(tc.pauses)+1 {
				t.Fatalf("tries %d, pauses %v, err %v", got, pauses, err)
			}
		})
	}
}

// The wait that was cut short ends the asking.
func TestTheAskingEndsWithTheDial(t *testing.T) {
	t.Parallel()
	tries := 0
	_, err := askAgain(context.Background(), true, func(context.Context, time.Duration) bool { return false }, func() (int, error) {
		tries++
		return 0, &relay.RefusedError{Reason: relay.ReasonUnavailable}
	})
	if tries != 1 || err == nil {
		t.Fatalf("tries %d, err %v", tries, err)
	}
}
