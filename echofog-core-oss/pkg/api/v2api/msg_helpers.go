package v2api

import (
	"regexp"
	"strings"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// The small helpers the chats, groups, files and calls share (E19-2c): moved out of the facade so that the
// message backend can follow. The facade keeps its old names over them.

func IsMedia(mime, name string) bool {
	if strings.HasPrefix(mime, "image/") || strings.HasPrefix(mime, "video/") {
		return true
	}
	n := strings.ToLower(name)
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".gif", ".webp", ".heic", ".mp4", ".mov", ".webm", ".mkv"} {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return false
}

// ParseCallInvite reads the call invitation that InviteToCall sends as a chat message:
// "fogcall://<call id>/<coordinator peer id>".
func ParseCallInvite(text string) (callID, coordinator string, ok bool) {
	rest, found := strings.CutPrefix(text, CallInvitePrefix)
	if !found {
		return "", "", false
	}
	callID, coordinator, found = strings.Cut(rest, "/")
	if !found || callID == "" || coordinator == "" {
		return "", "", false
	}
	return callID, coordinator, true
}

func ThumbOK(s string) string {
	if len(s) > MaxThumb {
		return ""
	}
	return s
}

func ChannelFrom(ch convlog.Channel) ChannelDTO {
	return ChannelDTO{ID: ch.ID, Name: ch.Name, Voice: ch.Voice, Topic: ch.Topic, ReadOnly: ch.ReadOnly, Broadcast: ch.Broadcast, Position: ch.Position,
		Parent: ch.Parent, Category: ch.Category, SlowSecs: ch.SlowSecs, Open: ch.Open, Overrides: ch.Overrides}
}

func ClipStream(c *app.ClipNote) string {
	if c == nil {
		return ""
	}
	return c.Stream
}

func ClipSeconds(c *app.ClipNote) int {
	if c == nil {
		return 0
	}
	return c.Seconds
}

func ScrawlFrom(s *app.ScrawlSeg) *ScrawlDTO {
	if s == nil {
		return nil
	}
	out := &ScrawlDTO{Color: s.Color, Width: s.Width, Points: make([]ScrawlPointDTO, len(s.Points))}
	for i, p := range s.Points {
		out.Points[i] = ScrawlPointDTO{T: p.T, X: p.X, Y: p.Y}
	}
	return out
}

func DiceFrom(d *app.DiceView) *DiceDTO {
	if d == nil {
		return nil
	}
	return &DiceDTO{Roll: d.Roll, Opener: d.Opener, Sides: d.Sides, Phase: d.Phase, Parts: d.Parts, Value: d.Value,
		Verified: d.Verified, Reroll: d.Reroll, Reason: d.Reason, AtFault: d.AtFault}
}

func DanmakuFrom(d *app.DanmakuMsg) *DanmakuDTO {
	if d == nil {
		return nil
	}
	return &DanmakuDTO{Text: d.Text, Tone: d.Tone}
}

func GroupCallFrom(i app.GroupCallInfo) GroupCall {
	return GroupCall{Room: i.Room, Members: i.Members, CallID: i.CallID, Coordinator: i.Coordinator, From: i.From, StartedAt: i.StartedAt, LastSeen: i.LastSeen}
}

// SnapTiles is the number a callsnap event carries, 0 for any other event.
func SnapTiles(s *app.SnapNote) int {
	if s == nil {
		return 0
	}
	return s.Tiles
}

// AttachmentScan bounds how much of a message is searched for links.
const AttachmentScan = 3000

// LinkRe finds a web link in a text.
var LinkRe = regexp.MustCompile(`(?i)\bhttps?://[^\s<>"'` + "`" + `]+`)

// MaxThumb bounds a thumbnail somebody else sent (ours are about 6 KB).
const MaxThumb = 16 << 10

// CallInvitePrefix starts the chat message that invites to a call.
const CallInvitePrefix = "fogcall://"
