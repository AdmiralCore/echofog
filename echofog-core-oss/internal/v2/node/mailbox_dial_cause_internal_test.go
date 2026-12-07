package node

import (
	"context"
	"errors"
	"testing"
)

// A dial of a mailbox relay that fails names its class for the journal of delivery.
func TestTheDialOfAMailboxRelayNamesItsClass(t *testing.T) {
	t.Parallel()
	_, err := mailboxDialer{r: &Runtime{}}.Dial(context.Background(), [32]byte{1})
	var named interface{ DialClass() string }
	if !errors.As(err, &named) || named.DialClass() != DialFailureClass(ErrClosed) {
		t.Fatalf("%v names no class of the dial", err)
	}
	if !errors.Is(err, ErrClosed) {
		t.Fatalf("%v is not the error of the dial", err)
	}
}
