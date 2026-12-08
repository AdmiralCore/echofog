package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// Scrawls over a stream (MSG-FUN-4, docs/protocol/v2/call-scrawls.md) and running comments (MSG-DANMAKU-1,
// docs/protocol/v2/call-danmaku.md): two types of the registry of call events (callevents.go). They are
// ephemeral: never in the conversation log, judged by the receiver, and switched by the room.

const (
	// scrawlGrid is the grid of a video frame: x and y are 0..scrawlGrid-1, a fraction of the picture.
	scrawlGrid        = 4096
	scrawlMaxPoints   = 24
	scrawlMaxT        = 2000 // ms from the start of a segment
	scrawlPressure    = 128
	scrawlMaxWidth    = 3
	danmakuMaxRunes   = 60
	maxCombining      = 2      // combining marks in a row on one letter
	zeroWidthJoiner   = 0x200D // the joiner of an emoji sequence
	callEventMaxBytes = 512
)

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

// ScrawlColor is the colour of a person in a call, from the node ID in hex: an index of the palette of
// doodles.md, 2..11 (never ink or paper). It is the same on every screen, and a sender cannot choose it.
func ScrawlColor(nodeHex string) int {
	h := uint32(2166136261) // FNV-1a, 32 bits, over the 32 bytes of the node ID
	raw := make([]byte, 0, 32)
	for i := 0; i+1 < len(nodeHex) && len(raw) < 32; i += 2 {
		hi, lo := unhex(nodeHex[i]), unhex(nodeHex[i+1])
		if hi < 0 || lo < 0 {
			return 2
		}
		raw = append(raw, byte(hi<<4|lo))
	}
	for _, b := range raw {
		h ^= uint32(b)
		h *= 16777619
	}
	return 2 + int(h%10)
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// ---- scrawl --------------------------------------------------------------------------------------------------

type scrawlWire struct {
	W int    `json:"w"`
	P string `json:"p"`
}

func decodeScrawl(w *callWire) (callPayload, bool) {
	if len(w.E) == 0 {
		return callPayload{}, false
	}
	var e scrawlWire
	if json.Unmarshal(w.E, &e) != nil || e.W < 1 || e.W > scrawlMaxWidth || e.P == "" {
		return callPayload{}, false
	}
	pts, err := chatpb.DecodePoints(e.P, scrawlGrid, scrawlGrid, scrawlMaxPoints, scrawlMaxT)
	if err != nil || len(pts) == 0 {
		return callPayload{}, false
	}
	seg := &ScrawlSeg{Width: e.W, Points: make([]ScrawlPoint, len(pts))}
	for i, p := range pts {
		if p.Pressure != scrawlPressure {
			return callPayload{}, false
		}
		seg.Points[i] = ScrawlPoint{T: int(p.T), X: p.X, Y: p.Y}
	}
	return callPayload{Scrawl: seg}, true
}

// SendRoomScrawl sends one segment of a scrawl to the room's call: 1..24 points in the video frame, a width
// class 1..3. The colour is not sent: every receiver gives the sender the colour of their node ID.
func (a *App) SendRoomScrawl(ctx context.Context, group, room, callID string, width int, points []ScrawlPoint) error {
	if len(points) == 0 || len(points) > scrawlMaxPoints || width < 1 || width > scrawlMaxWidth {
		return ErrBadGroup
	}
	enc := make([]chatpb.DoodlePoint, len(points))
	for i, p := range points {
		enc[i] = chatpb.DoodlePoint{T: int64(p.T), X: p.X, Y: p.Y, Pressure: scrawlPressure}
	}
	raw, err := json.Marshal(scrawlWire{W: width, P: chatpb.EncodeDoodlePoints(enc)})
	if err != nil {
		return ErrBadGroup
	}
	return a.sendCallEvent(ctx, a.registry().types["scrawl"], group, room, callID, callWire{E: raw})
}

// ---- running comment -----------------------------------------------------------------------------------------

type danmakuWire struct {
	Text string `json:"text"`
	Tone string `json:"tone,omitempty"`
}

// toneCodes are the nine tones of tones.md; any other code is read as no tone.
var toneCodes = map[string]bool{"whisper": true, "shout": true, "cry": true, "sad": true, "scared": true, "joy": true, "sarcasm": true, "love": true, "mystic": true}

// danmakuText trims a comment and checks it: 1..60 characters on one line, no control character and no
// bidirectional override. It returns the trimmed text.
func danmakuText(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > danmakuMaxRunes {
		return "", false
	}
	marks, visible := 0, false
	for _, r := range s {
		// one line of plain text: no control character, no line or paragraph separator, no bidirectional override
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 {
			return "", false
		}
		// invisible formatting characters (zero width, direction marks, joiners, soft hyphen, byte order mark) hide
		// text or make a comment that shows nothing; the one joiner an emoji sequence needs is the exception
		if unicode.Is(unicode.Cf, r) && r != zeroWidthJoiner {
			return "", false
		}
		if unicode.In(r, unicode.Mn, unicode.Me) {
			marks++
			if marks > maxCombining {
				return "", false // a letter that grows out of its track
			}
			continue
		}
		marks = 0
		if r != zeroWidthJoiner && !unicode.IsSpace(r) {
			visible = true
		}
	}
	if !visible {
		return "", false // marks and joiners only
	}
	return s, true
}

func decodeDanmaku(w *callWire) (callPayload, bool) {
	if len(w.E) == 0 {
		return callPayload{}, false
	}
	var e danmakuWire
	if json.Unmarshal(w.E, &e) != nil {
		return callPayload{}, false
	}
	text, ok := danmakuText(e.Text)
	if !ok {
		return callPayload{}, false
	}
	tone := e.Tone
	if !toneCodes[tone] {
		tone = "" // an unknown tone is a comment without a tone, not a refusal
	}
	return callPayload{Danmaku: &DanmakuMsg{Text: text, Tone: tone}}, true
}

// SendRoomDanmaku sends a running comment to the room's call.
func (a *App) SendRoomDanmaku(ctx context.Context, group, room, callID, text, tone string) error {
	t, ok := danmakuText(text)
	if !ok {
		return ErrBadGroup
	}
	raw, err := json.Marshal(danmakuWire{Text: t, Tone: tone})
	if err != nil {
		return ErrBadGroup
	}
	return a.sendCallEvent(ctx, a.registry().types["danmaku"], group, room, callID, callWire{E: raw})
}

// registerScrawls adds the types of scrawls and running comments.
func registerScrawls(r *eventRegistry) {
	r.register(eventType{
		Kind: "scrawl", Screen: "callscrawl", Size: callEventMaxBytes, Burst: 5, Window: time.Second,
		Who: whoMember, Switch: "scrawl", NeverJournal: true, OffErr: ErrScrawlsOff, FastErr: ErrEventTooFast,
		Decode: decodeScrawl,
		Fill: func(ev *GroupEvent, p callPayload) {
			seg := *p.Scrawl
			seg.Color = ScrawlColor(ev.From)
			ev.Scrawl = &seg
		},
	})
	r.register(eventType{
		Kind: "danmaku", Screen: "calldanmaku", Size: callEventMaxBytes, Burst: 1, Window: 2 * time.Second,
		Who: whoMember, Switch: "danmaku", NeverJournal: true, OffErr: ErrCommentsOff, FastErr: ErrEventTooFast,
		Decode: decodeDanmaku,
		Fill:   func(ev *GroupEvent, p callPayload) { ev.Danmaku = p.Danmaku },
	})
}
