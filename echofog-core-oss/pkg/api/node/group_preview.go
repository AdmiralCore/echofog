package node

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/groups"
)

type GroupInvitePreview = v2api.GroupInvitePreview

// InspectGroupInvite reads a group invitation (any of its forms) without joining: the group's
// creator signature is checked, so the title is the one its creator gave.
func (n *v1GroupBackend) InspectGroupInvite(text string) (GroupInvitePreview, error) {
	invite := groupInviteText(text)
	var g *groups.GroupGenesisManifest
	var w groupWire
	switch {
	case strings.HasPrefix(invite, inviteScheme2):
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(invite, inviteScheme2))
		if err != nil || json.Unmarshal(raw, &w) != nil || w.Genesis == nil {
			return GroupInvitePreview{}, errors.New("malformed invite")
		}
		g = w.Genesis
	case strings.HasPrefix(invite, inviteScheme):
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(invite, inviteScheme))
		var old groups.GroupGenesisManifest
		if err != nil || json.Unmarshal(raw, &old) != nil {
			return GroupInvitePreview{}, errors.New("malformed invite")
		}
		g = &old
	default:
		return GroupInvitePreview{}, errors.New("not a group invite")
	}
	if groups.VerifyGenesis(g) != nil {
		return GroupInvitePreview{}, errors.New("the invitation's group is not signed by its creator")
	}
	p := GroupInvitePreview{GroupID: g.GroupID, Title: g.Title, Kind: "group", Members: len(w.Members), Approval: w.Ap}
	if len([]rune(p.Title)) > maxGroupTitle {
		p.Title = string([]rune(p.Title)[:maxGroupTitle])
	}
	switch g.Type {
	case groups.GroupTypePublicChannel:
		p.Kind = "channel"
	case groups.GroupTypeOpenSwarm:
		p.Kind = "room"
	}
	if w.Inv != nil {
		p.Exp = w.Inv.Exp
		p.Expired = w.Inv.Exp > 0 && time.Now().Unix() > w.Inv.Exp
	}
	if f, err := n.groupsFacade(); err == nil {
		f.mu.Lock()
		if f.load() == nil {
			_, err := f.mgr.GetMemberRole(g.GroupID, f.selfID)
			p.Joined = err == nil
		}
		f.mu.Unlock()
	}
	return p, nil
}
