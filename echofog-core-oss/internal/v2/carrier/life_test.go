package carrier

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// A UDP attempt outlives the dial that started it, to learn whether UDP gets through. It was cut
// off from every cancellation, so it also outlived the node: a stopped node went on dialing until
// the carrier's own deadline (CALL-RELAY-1b: the goroutines a test of the node found after Stop).
// With a Life it ends with its owner, and says nothing about the network then.
func TestUDPAttemptLeftBehindEndsWithTheOwnerOfTheDial(t *testing.T) {
	started := make(chan struct{})
	ended := make(chan error, 1)
	reg := NewRegistry()
	reg.RegisterDialer(objects.SuiteReality2QUIC, dialFunc(func(ctx context.Context, _ DialRequest) (mux.Carrier, error) {
		close(started)
		<-ctx.Done()
		ended <- ctx.Err()
		return nil, ctx.Err()
	}))
	attempts := []Attempt{{Kind: AttemptCarrier, Suite: objects.SuiteReality2QUIC,
		Addr: &pb.Addr{Suite: objects.SuiteReality2QUIC, Host: "192.0.2.1", Port: 443}}}
	life, stopOwner := context.WithCancel(context.Background())
	defer stopOwner()
	udp := NewUDPBlock(newFakeClock(), nil)
	cfg := DialConfig{Registry: reg, Clock: newFakeClock(), UDP: udp, Life: life,
		NetworkID: func() string { return "n1" }}

	ctx, giveUp := context.WithCancel(context.Background())
	dialed := make(chan error, 1)
	go func() {
		_, _, err := Dial(ctx, DialRequest{}, attempts, cfg)
		dialed <- err
	}()
	<-started
	giveUp()
	if err := <-dialed; !errors.Is(err, context.Canceled) {
		t.Fatalf("the abandoned dial: %v", err)
	}
	// the caller gave up; the attempt is still the owner's
	select {
	case err := <-ended:
		t.Fatalf("the UDP attempt ended with the caller (%v): it is meant to run to its deadline", err)
	case <-time.After(200 * time.Millisecond):
	}

	stopOwner()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the UDP attempt went on after its owner stopped")
	}
	time.Sleep(50 * time.Millisecond)
	if n := udpFails(udp, "n1"); n != 0 {
		t.Fatalf("stopping counted as %d UDP failures", n)
	}
}
