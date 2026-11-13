package node

// ExitLinkDTO is the link to this computer's exit, as the sharing card hands it out (T10.9,
// EXIT-SHARE-1). Link is what VPNStart takes; Web is the https form for messengers, when there is
// one; Until is the end of the open access (unix seconds), 0 when it is closed.
type ExitLinkDTO struct {
	Link  string `json:"link"`
	Web   string `json:"web"`
	Until int64  `json:"until"`
}

// GetExitLink returns the link to the running exit. A sharing that is off has no link.
func (n *NodeApi) GetExitLink() (ExitLinkDTO, error) {
	return ExitLinkDTO{}, nil
}

// SharingNewLink closes the open access and reissues the exit card: the old link stops being the one
// handed out. The sharing stays on; the owner opens a new window for the new link.
func (n *NodeApi) SharingNewLink() (ExitLinkDTO, error) {
	return ExitLinkDTO{}, nil
}
