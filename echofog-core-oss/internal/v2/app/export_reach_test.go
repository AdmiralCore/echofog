package app

import "context"

// RefreshSpacesForTest runs one pass of the space worker.
func (a *App) RefreshSpacesForTest(ctx context.Context) bool { return a.refreshSpaces(ctx) }

// SnapshotLinkForTest is the invitation a group file without a password carries.
func (a *App) SnapshotLinkForTest(raw []byte, _ string) (string, error) {
	d, err := openSnapshot(raw, "")
	if err != nil {
		return "", err
	}
	return d.Invite, nil
}

// RecodeInviteForTest signs the invitation of a link of this node again with another c and d.
func (a *App) RecodeInviteForTest(link string, card, secret []byte, d []string) (string, error) {
	p, err := a.cfg.Groups.parseInvite(link)
	if err != nil {
		return "", err
	}
	p.C, p.D = nil, d
	if card != nil {
		p.C = &inviteWay{Card: card, S: secret}
	}
	return a.cfg.Groups.encodeInvite(p)
}

// ParseInviteForTest reads a link: whether it carries c and how many keys d has.
func (a *App) ParseInviteForTest(link string) (way bool, d int, err error) {
	p, err := a.cfg.Groups.parseInvite(link)
	if err != nil {
		return false, 0, err
	}
	return p.C != nil, len(p.D), nil
}
