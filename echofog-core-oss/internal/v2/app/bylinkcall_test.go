package app_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

func (p *chatPort) SendCall([32]byte, *chatpb.CallSignal) ([16]byte, error) { return [16]byte{}, nil }
func (p *chatPort) AskAddress(context.Context, [32]byte)                    {}

func TestACallOfOneByThePublicLinkReachesTheScreenAsAMissedOne(t *testing.T) {
	_, a, b := strangerWrites(t)
	b.app.LinkLetter(a.node, true)
	var got []app.CallState
	defer b.app.Ring().Subscribe(func(e app.CallEvent) { got = append(got, e.State) })()
	b.app.OnCallSignal(a.node, &chatpb.CallSignal{CallId: "call_l", Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: make([]byte, 32)}, time.Now())
	if !slices.Equal(got, []app.CallState{app.CallMissed}) {
		t.Fatalf("%v", got)
	}
}
