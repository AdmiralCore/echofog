package node

import (
	"context"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// Scrawls over a stream, running comments and the room's switches of call events (MSG-FUN-4, MSG-DANMAKU-1,
// docs/protocol/v2/call-events.md). Like the throws they are kept apart from v2GroupCalls, so that a call
// backend without them still answers the rest of the call API.

// ScrawlPointDTO is one point of a scrawl segment: milliseconds from its start and a place in the video
// frame (0..4095 on both axes).
type ScrawlPointDTO struct {
	T int `json:"t"`
	X int `json:"x"`
	Y int `json:"y"`
}

// ScrawlDTO is a scrawl segment a screen draws; the colour is the sender's, chosen by the receiving node.
type ScrawlDTO struct {
	Color  int              `json:"color"`
	Width  int              `json:"width"`
	Points []ScrawlPointDTO `json:"points"`
}

// DanmakuDTO is a running comment a screen shows.
type DanmakuDTO struct {
	Text string `json:"text"`
	Tone string `json:"tone,omitempty"`
}

type v2GroupOverlay interface {
	SendRoomScrawl(ctx context.Context, group, room, callID string, width int, points []app.ScrawlPoint) error
	SendRoomDanmaku(ctx context.Context, group, room, callID, text, tone string) error
	SetRoomSwitch(ctx context.Context, group, room, name string, allowed bool) error
}

var _ v2GroupOverlay = (*app.App)(nil)

func (b *v2CallBackend) overlayLayer() (v2GroupOverlay, error) {
	g, err := b.groupCalls()
	if err != nil {
		return nil, err
	}
	o, ok := g.(v2GroupOverlay)
	if !ok {
		return nil, errCallLayerOff
	}
	return o, nil
}

func (n *NodeApi) v2Overlay() (v2GroupOverlay, error) {
	b, ok := n.backends.call.(*v2CallBackend)
	if !ok {
		return nil, errCallLayerOff
	}
	return b.overlayLayer()
}

// SendRoomScrawl sends one segment of a scrawl over the stream of a voice room's call.
func (n *NodeApi) SendRoomScrawl(groupID, room, callID string, width int, points []ScrawlPointDTO) error {
	o, err := n.v2Overlay()
	if err != nil {
		return err
	}
	pts := make([]app.ScrawlPoint, len(points))
	for i, p := range points {
		pts[i] = app.ScrawlPoint{T: p.T, X: p.X, Y: p.Y}
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(o.SendRoomScrawl(ctx, groupID, room, callID, width, pts))
}

// SendRoomDanmaku sends a running comment over the stream of a voice room's call.
func (n *NodeApi) SendRoomDanmaku(groupID, room, callID, text, tone string) error {
	o, err := n.v2Overlay()
	if err != nil {
		return err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(o.SendRoomDanmaku(ctx, groupID, room, callID, text, tone))
}

// SetRoomSwitch turns a kind of call events ("throw", "scrawl", "danmaku") on or off in a voice room: the
// room's moderator only.
func (n *NodeApi) SetRoomSwitch(groupID, room, name string, allowed bool) error {
	o, err := n.v2Overlay()
	if err != nil {
		return err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(o.SetRoomSwitch(ctx, groupID, room, name, allowed))
}

func scrawlDTO(s *app.ScrawlSeg) *ScrawlDTO {
	if s == nil {
		return nil
	}
	out := &ScrawlDTO{Color: s.Color, Width: s.Width, Points: make([]ScrawlPointDTO, len(s.Points))}
	for i, p := range s.Points {
		out.Points[i] = ScrawlPointDTO{T: p.T, X: p.X, Y: p.Y}
	}
	return out
}

func danmakuDTO(d *app.DanmakuMsg) *DanmakuDTO {
	if d == nil {
		return nil
	}
	return &DanmakuDTO{Text: d.Text, Tone: d.Tone}
}
