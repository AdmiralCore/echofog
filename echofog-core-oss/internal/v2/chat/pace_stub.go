package chat

import (
	"context"
	"errors"
)

// ErrPaceFull is a DELIVER refused because too many wait for a turn.
var ErrPaceFull = errors.New("chat: too many DELIVERs wait for their turn")

const (
	classBulk         = 3
	paceWaitersDevice = 256
)

func withClass(ctx context.Context, _ int) context.Context { return ctx }

func (p *pacer) waitingFor([32]byte) int { return 0 }
