package node

import (
	"encoding/base64"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The pose set of a member of a group (MSG-AVA-1, docs/protocol/v2/avatars-live.md). It has no v1 counterpart, so it
// exists only while the app layer is attached. A change reaches the screen as a group:event of kind "avatar".

// AvatarSetDTO is the poses of one member (a node ID): six slots, each a base64 picture ("" for an empty slot).
type AvatarSetDTO struct {
	Node  string   `json:"node"`
	Poses []string `json:"poses"`
}

// GroupAvatars is the pose sets of the members of a group that have one.
func (n *NodeApi) GroupAvatars(groupID string) ([]AvatarSetDTO, error) {
	b, err := n.v2msg()
	if err != nil {
		return nil, err
	}
	es, err := b.App().GroupAvatars(groupID)
	if err != nil {
		return nil, v2Err(err)
	}
	out := make([]AvatarSetDTO, 0, len(es))
	for _, e := range es {
		d := AvatarSetDTO{Node: e.Node, Poses: make([]string, len(e.Poses))}
		for i, p := range e.Poses {
			if len(p) > 0 {
				d.Poses[i] = base64.StdEncoding.EncodeToString(p)
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// GroupAvatarPose sets one pose (slot 0..5) of this member in a group; "" takes the pose away. The members check it
// again when it arrives.
func (n *NodeApi) GroupAvatarPose(groupID string, slot int, imageBase64 string) error {
	b, err := n.v2msg()
	if err != nil {
		return err
	}
	var img []byte
	if imageBase64 != "" {
		if len(imageBase64) > base64.StdEncoding.EncodedLen(1<<20) {
			return &v2UserError{Msg: app.UserMessage(app.ErrAvatarBad)} // refused before it is decoded
		}
		if img, err = base64.StdEncoding.DecodeString(imageBase64); err != nil {
			return &v2UserError{Msg: "Не удалось прочитать картинку"}
		}
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(b.App().GroupAvatarPose(ctx, groupID, slot, img))
}
