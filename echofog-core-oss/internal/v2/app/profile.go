package app

// NoticeLinkRequest: somebody wrote by the public link and waits among the new ones.
const NoticeLinkRequest NoticeKind = "link-request"

// LinkLetter takes the news that account introduced itself in the queue of a link of ours.
func (a *App) LinkLetter(account [32]byte, public bool) {}

// LinkRequests lists those who wrote by the public link and are no contacts yet.
func (a *App) LinkRequests() ([]ConvEntry, error) { return nil, nil }

// ContactProfile is the name and the picture a contact gave of itself.
func (a *App) ContactProfile(node string) (name string, avatar []byte, ok bool) {
	return "", nil, false
}
