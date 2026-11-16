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

// DiceDTO is what a screen draws of a fair roll of dice or a coin (MSG-DICE-1, docs/protocol/v2/dice.md section 14).
// It carries no secret and no commitment. "Verified" is a property of this node: every check of dice.md section 8
// held here.
type DiceDTO struct {
	Roll     string   `json:"roll"`
	Opener   string   `json:"opener"`
	Sides    int      `json:"sides"`
	Phase    string   `json:"phase"` // open, close, result, void, uncheckable, info
	Parts    []string `json:"parts,omitempty"`
	Value    int      `json:"value,omitempty"`
	Verified bool     `json:"verified,omitempty"`
	Reroll   int      `json:"reroll,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	AtFault  []string `json:"atFault,omitempty"`
}

type v2GroupOverlay interface {
	SendRoomScrawl(ctx context.Context, group, room, callID string, width int, points []app.ScrawlPoint) error
	SendRoomDanmaku(ctx context.Context, group, room, callID, text, tone string) error
	SetRoomSwitch(ctx context.Context, group, room, name string, allowed bool) error
	RollDice(ctx context.Context, group, room, callID string, sides int) error
	SetDiceParticipation(on bool)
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

// RollDice opens a fair roll of a die (4, 6, 8, 10, 12, 20 sides) or a coin (2) among the people in a voice room's call.
// The result comes as a "calldice" group event on every node of the call.
func (n *NodeApi) RollDice(groupID, room, callID string, sides int) error {
	o, err := n.v2Overlay()
	if err != nil {
		return err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(o.RollDice(ctx, groupID, room, callID, sides))
}

// SetDiceParticipation says whether this node takes part in the rolls of others: off, the person only watches.
func (n *NodeApi) SetDiceParticipation(on bool) error {
	o, err := n.v2Overlay()
	if err != nil {
		return err
	}
	o.SetDiceParticipation(on)
	return nil
}

// SetRoomSwitch turns a kind of call events ("throw", "scrawl", "danmaku", "dice") on or off in a voice room: the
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

func diceDTO(d *app.DiceView) *DiceDTO {
	if d == nil {
		return nil
	}
	return &DiceDTO{Roll: d.Roll, Opener: d.Opener, Sides: d.Sides, Phase: d.Phase, Parts: d.Parts, Value: d.Value,
		Verified: d.Verified, Reroll: d.Reroll, Reason: d.Reason, AtFault: d.AtFault}
}

func danmakuDTO(d *app.DanmakuMsg) *DanmakuDTO {
	if d == nil {
		return nil
	}
	return &DanmakuDTO{Text: d.Text, Tone: d.Tone}
}
