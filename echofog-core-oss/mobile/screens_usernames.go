package mobile

import "github.com/echofog/echofog-core/pkg/api/v2api"

// User names (docs/protocol/v2/names.md). Stubs with the desktop's signatures, until the core has its own methods.
// NamesState says that names are not available, so the page shows nothing of them; every other call is refused.
// The statuses and the flags are those of the desktop's App (echofog-desktop-oss/app_names.go).

type namesState struct {
	Available  bool          `json:"available"`
	Name       string        `json:"name"`
	Findable   bool          `json:"findable"`
	Renewed    int64         `json:"renewed"`
	RenameFrom int64         `json:"renameFrom"`
	Pending    *namesPending `json:"pending"`
	Weekly     bool          `json:"weekly"`
}

type namesPending struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	RetryAt int64  `json:"retryAt"`
}

type namesAnswer struct {
	Status  string `json:"status"`
	RetryAt int64  `json:"retryAt"`
}

type namesFound struct {
	Status  string   `json:"status"`
	Names   []string `json:"names"`
	More    bool     `json:"more"`
	RetryAt int64    `json:"retryAt"`
}

type namesAdded struct {
	Status        string `json:"status"`
	PeerID        string `json:"peerId"`
	MovedVerified bool   `json:"movedVerified"`
	RetryAt       int64  `json:"retryAt"`
}

type namesContact struct {
	Status  string `json:"status"`
	Name    string `json:"name"`
	Checked int64  `json:"checked"`
	Moved   bool   `json:"moved"`
}

// userNameMethods are the names of the screens of user names.
func (i *instance) userNameMethods() map[string]any {
	return map[string]any{
		"NamesState":        func() (namesState, error) { return namesState{}, nil },
		"NamesClaim":        func(name string, findable bool) (namesAnswer, error) { return namesAnswer{}, v2api.ErrNotBuilt },
		"NamesSetFindable":  func(on bool) (namesAnswer, error) { return namesAnswer{}, v2api.ErrNotBuilt },
		"NamesRelease":      func() (namesAnswer, error) { return namesAnswer{}, v2api.ErrNotBuilt },
		"NamesSearch":       func(prefix string) (namesFound, error) { return namesFound{}, v2api.ErrNotBuilt },
		"NamesAdd":          func(name string, consent, newKey bool) (namesAdded, error) { return namesAdded{}, v2api.ErrNotBuilt },
		"NamesOfContact":    func(peerID string) (namesContact, error) { return namesContact{}, v2api.ErrNotBuilt },
		"NamesCheckContact": func(peerID string) (namesContact, error) { return namesContact{}, v2api.ErrNotBuilt },
		"NamesSetWeekly":    func(on bool) error { return v2api.ErrNotBuilt },
	}
}
