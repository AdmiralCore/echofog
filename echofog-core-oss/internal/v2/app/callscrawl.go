package app

import "context"

// Scrawls over a stream (MSG-FUN-4, docs/protocol/v2/call-scrawls.md) and running comments (MSG-DANMAKU-1,
// docs/protocol/v2/call-danmaku.md): two types of the registry of call events. This file is a stub that
// lets the tests compile; the types follow in the next commit.

// ScrawlPoint is one point of a segment: milliseconds from its start, and a place in the video frame
// (0..4095 on both axes).
type ScrawlPoint struct{ T, X, Y int }

// ScrawlSeg is a segment of a scrawl as the screen gets it.
type ScrawlSeg struct {
	Color  int // the sender's colour, decided by the receiver
	Width  int // 1 thin, 2 normal, 3 thick
	Points []ScrawlPoint
}

// DanmakuMsg is a running comment as the screen gets it.
type DanmakuMsg struct {
	Text string
	Tone string
}

// ScrawlColor is the colour of a person in a call, from the node ID in hex: an index of the palette, 2..11.
func ScrawlColor(nodeHex string) int { return 0 }

// SendRoomScrawl sends one segment of a scrawl to the room's call.
func (a *App) SendRoomScrawl(ctx context.Context, group, room, callID string, width int, points []ScrawlPoint) error {
	return ErrBadGroup
}

// SendRoomDanmaku sends a running comment to the room's call.
func (a *App) SendRoomDanmaku(ctx context.Context, group, room, callID, text, tone string) error {
	return ErrBadGroup
}
