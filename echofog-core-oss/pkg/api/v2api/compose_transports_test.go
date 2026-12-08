package v2api

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/node"
)

type countingCarry struct{ n int }

func (a *countingCarry) Publish(context.Context, convlog.Conv, []byte) error { a.n++; return nil }
func (a *countingCarry) FetchSince(context.Context, convlog.Conv, []byte) ([]byte, error) {
	return nil, nil
}
func (a *countingCarry) Subscribe(context.Context, convlog.Conv, func()) func() { return func() {} }

type noHold struct{}

func (noHold) Name() string { return "none" }
func (noHold) Send(context.Context, *chat.Parcel) (chat.Result, error) {
	return chat.Result{}, nil
}

func TestComposeHandsTheCarrierListsDown(t *testing.T) {
	h := newHost(t, nil)
	var seen node.Config
	a := &countingCarry{}
	h.cfg.Node.ChatHolds = []chat.Carrier{noHold{}}
	h.cfg.SpaceTransports = func(convlog.Conv) []convsync.SpaceTransport { return []convsync.SpaceTransport{a} }
	h.cfg.OnConfig = func(c *node.Config) { seen = *c }
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if len(seen.ChatHolds) != 1 {
		t.Errorf("the node got %d holds", len(seen.ChatHolds))
	}
	_ = c.Convs.Publish(context.Background(), convlog.Group("g1"), []byte("x"))
	if a.n != 1 {
		t.Errorf("the transport was asked %d times", a.n)
	}
}
