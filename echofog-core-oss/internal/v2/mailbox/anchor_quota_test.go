package mailbox

import (
	"context"
	"fmt"
	"testing"
)

// takingForwarder is a next relay that stores whatever it is handed.
type takingForwarder struct{}

func (takingForwarder) Connected([]byte) bool { return true }

func (takingForwarder) Forward(context.Context, Forward) (uint32, error) { return StatusStored, nil }

// The count of letters is of no use when their bytes run out first.
func TestOneNodeHandsItsAnchorFiftyThousandLettersOfThreeKilobytes(t *testing.T) {
	limits := AnchorLimits()
	f := newRelay(t, newTestClock(), func(c *Config) { c.Forwarder, c.Limits = takingForwarder{}, &limits })
	p := f.fx.peer(2)
	sealed := make([]byte, 3<<10)
	for i := range 50_000 {
		st, err := f.fx.srv.Forward(context.Background(), p, Forward{Req: 1, Relay: make([]byte, 32), Sealed: sealed})
		if err != nil || st != StatusStored {
			t.Fatalf("letter %d: status %d, %v", i+1, st, err)
		}
	}
	if limits.QuotaBytesPerDay != 512<<20 || DefaultLimits().QuotaBytesPerDay != 50<<20 {
		t.Fatalf("bytes a day: an anchor %d, an ordinary relay %d", limits.QuotaBytesPerDay, DefaultLimits().QuotaBytesPerDay)
	}
}

// The author of a big space hands its anchor a letter a member for everything that happens there:
// more than the 5000 a day of an ordinary relay.
func TestOneNodeHandsItsAnchorSixThousandLettersADay(t *testing.T) {
	limits := AnchorLimits()
	f := newRelay(t, newTestClock(), func(c *Config) { c.Forwarder, c.Limits = takingForwarder{}, &limits })
	p := f.fx.peer(2)
	for i := range 6000 {
		st, err := f.fx.srv.Forward(context.Background(), p, Forward{Req: 1, Relay: make([]byte, 32), Sealed: []byte(fmt.Sprint("letter ", i))})
		if err != nil || st != StatusStored {
			t.Fatalf("letter %d: status %d, %v", i+1, st, err)
		}
	}
	if got := DefaultLimits().QuotaItemsPerDay; got != 5000 {
		t.Fatalf("an ordinary relay takes %d a day", got)
	}
}
