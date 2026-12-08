package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// dialFailed is an error of a dial that names its class, as the node's does.
type dialFailed struct{ error }

func (dialFailed) DialClass() string { return "timeout" }

// A forwarding relay that was not reached is written with what stopped it, in words of our own and
// with nothing the error itself holds.
func TestTheLineOfARelayNotReachedSaysWhatStoppedIt(t *testing.T) {
	reached := func(err error) error { return named(fmt.Errorf("secret-address 10.1.2.3: %w", err)) }
	cases := []struct {
		err  error
		want string
	}{
		{reached(mux.ErrTooManyStreams), "too-many-streams"},
		{reached(mux.ErrNoPath), "no-path"},
		{reached(mux.ErrGoingAway), "going-away"},
		{reached(mux.ErrSessionClosed), "session-closed"},
		{reached(mux.ErrPathFailed), "path-failed"},
		{reached(&mux.CloseError{Code: 5, Reason: "secret-reason", Remote: true}), `"stream-closed code=5"`},
		{reached(&mux.ResetError{Code: 7, Remote: true}), `"stream-reset code=7"`},
		{reached(io.EOF), "stream-ended"},
		{reached(dialFailed{errors.New("dial udp 10.1.2.3:9")}), "dial-timeout"},
		{reached(errors.New("something at 10.1.2.3")), "other"},
	}
	m, f, _, c := newMail(t)
	for _, v := range [][32]byte{{1}, {2}} {
		f.status[v] = mailbox.StatusRelayUnreachable
	}
	cases = append(cases, struct {
		err  error
		want string
	}{heldBy(m.DepositTo(context.Background(), target(7, c.Now().Add(time.Hour)), []byte("e"))), "status-unreachable"})
	for _, tc := range cases {
		out := &lines{}
		s := &Service{cfg: ServiceConfig{Log: slog.New(slog.NewTextHandler(out, nil))}}
		_ = s.dlDeposit(&item{}, tc.err)
		got := out.String()
		if !strings.Contains(got, "reason=dial ") || !strings.Contains(got, "cause="+tc.want) {
			t.Errorf("want cause %s: %s", tc.want, got)
		}
		if strings.Contains(got, "10.1.2.3") || strings.Contains(got, "secret") {
			t.Errorf("the line holds what the error holds: %s", got)
		}
	}
}
