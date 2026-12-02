package v2api

import (
	"encoding/base64"
	"encoding/hex"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// StageSpeakers are the roster's call peers in hex; a malformed one is left out.
func StageSpeakers(sp []string) []string {
	out := []string{}
	for _, p := range sp {
		if h := stagePeerHex(p); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// stagePeerHex is a call peer (base64url, 32 bytes) in hex; "" when it is not one.
func stagePeerHex(p string) string {
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil || len(raw) != 32 {
		return ""
	}
	return hex.EncodeToString(raw)
}

// StageEventKind says whether a group event kind belongs to the stage.
func StageEventKind(k string) bool { return k == "callstage" || k == "callhand" || k == "callyou" }

// StageGroupEvent is the part of a stage event the screen reads, in the screen's forms.
func StageGroupEvent(ev app.GroupEvent) GroupEvent {
	return GroupEvent{Kind: ev.Kind, GroupID: ev.Group, Room: ev.Room, CallID: ev.CallID, From: ev.From, Phase: ev.Phase, Mode: ev.Mode, Epoch: ev.Epoch, Speakers: StageSpeakers(ev.Speakers), Up: ev.Up}
}
