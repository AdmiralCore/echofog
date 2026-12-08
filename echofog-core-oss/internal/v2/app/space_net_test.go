package app

import (
	"context"
	"testing"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

type shortNet struct {
	SendNet
	short int
}

func (n *shortNet) SendSpace(context.Context, [32]byte, *chatpb.PersonalMessageProto) ([16]byte, error) {
	n.short++
	return [16]byte{1}, nil
}

// The tracker of states keeps the short way of the network under it.
func TestTheStatesKeepTheShortWayOfTheNetwork(t *testing.T) {
	n := &shortNet{}
	short, ok := NewChatStates().Wrap(n).(convsync.SpaceNet)
	if !ok {
		t.Fatal("no short way")
	}
	if err := short.SendSpace(context.Background(), [32]byte{2}, &chatpb.PersonalMessageProto{}); err != nil || n.short != 1 {
		t.Fatalf("%v, %d", err, n.short)
	}
}
