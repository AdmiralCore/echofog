package mailbox

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// silentForwarder is a next relay that never answers.
type silentForwarder struct{}

func (silentForwarder) Connected([]byte) bool { return true }

func (silentForwarder) Forward(ctx context.Context, _ Forward) (uint32, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

// The sender gives a FORWARD 20 s. F has to say that the next relay is silent before that, or the
// sender hears nothing at all.
func TestForwardingRelayRefusesASilentNextRelayBeforeTheSenderGivesUp(t *testing.T) {
	var asked []time.Duration
	journal := &bytes.Buffer{}
	f := newRelay(t, newTestClock(), func(c *Config) {
		c.Forwarder = silentForwarder{}
		c.Log = slog.New(slog.NewTextHandler(journal, nil))
		c.After = func(d time.Duration) <-chan time.Time { // the time is up at once
			asked = append(asked, d)
			ch := make(chan time.Time, 1)
			ch <- time.Time{}
			return ch
		}
	})
	st, err := f.fx.srv.Forward(context.Background(), f.fx.peer(2), Forward{Req: 1, Relay: make([]byte, 32), Sealed: []byte("sealed")})
	if err != nil || st != StatusRefused {
		t.Fatalf("status %d, %v", st, err)
	}
	if len(asked) != 1 || asked[0] != 15*time.Second || asked[0] >= ForwardTimeout {
		t.Fatalf("F waited %v of the sender's %v", asked, ForwardTimeout)
	}
	if !strings.Contains(journal.String(), "no answer of the next anchor") {
		t.Fatalf("the journal of F does not say why: %q", journal.String())
	}
}
