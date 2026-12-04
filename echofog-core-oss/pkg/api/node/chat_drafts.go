package node

import "github.com/echofog/echofog-core/pkg/dto"

// ChatDraftPut keeps what is written in a field and not sent; an empty one is forgotten. Local to this device,
// protocol 2 only.
func (n *NodeApi) ChatDraftPut(d dto.DraftDTO) error {
	b, err := n.v2msg()
	if err != nil {
		return err
	}
	return b.ChatDraftPut(d)
}

// ChatDrafts lists the drafts kept.
func (n *NodeApi) ChatDrafts() ([]dto.DraftDTO, error) {
	b, err := n.v2msg()
	if err != nil {
		return nil, err
	}
	return b.ChatDrafts()
}
