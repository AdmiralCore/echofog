package main

import api "github.com/echofog/echofog-core/pkg/api/node"

// User names (echofog-core-oss/docs/protocol/v2/names.md). Stubs: the signatures the window calls, until the core
// has its own. NamesState says that names are not available, so the window shows nothing of them. Times are unix
// seconds. A status is "ok", the name of a refusal of the specification, "unavailable", "no-relay" or "too-hard";
// adding a contact also says "not-found". The core solves a new puzzle and sends again by itself: "puzzle" is said
// only while it does so.

// NamesStateDTO is the user's own name.
type NamesStateDTO struct {
	Available  bool             `json:"available"`
	Name       string           `json:"name"`
	Findable   bool             `json:"findable"`
	Renewed    int64            `json:"renewed"`
	RenameFrom int64            `json:"renameFrom"`
	Pending    *NamesPendingDTO `json:"pending"`
	Weekly     bool             `json:"weekly"` // contacts' names are checked once a week; off by default
}

// NamesPendingDTO is a change that waits to be sent or confirmed.
type NamesPendingDTO struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	RetryAt int64  `json:"retryAt"`
}

// NamesAnswerDTO answers a claim, a change of "find me by name" or a release.
type NamesAnswerDTO struct {
	Status  string `json:"status"`
	RetryAt int64  `json:"retryAt"`
}

// NamesFoundDTO answers a search by the beginning of a name: at most 20 names.
type NamesFoundDTO struct {
	Status  string   `json:"status"`
	Names   []string `json:"names"`
	More    bool     `json:"more"`
	RetryAt int64    `json:"retryAt"`
}

// NamesAddedDTO answers adding a contact by an exact name. Nothing is added with status "key-changed" (the name leads
// to another key than the one pinned: the user is asked, and the call is made again with newKey) or
// "entry-needs-consent" (the call is made again with consent).
type NamesAddedDTO struct {
	Status        string `json:"status"`
	PeerID        string `json:"peerId"`
	MovedVerified bool   `json:"movedVerified"` // "key-changed": the pinned contact's safety code had been compared
	RetryAt       int64  `json:"retryAt"`
}

// NamesContactDTO is the name of a contact.
type NamesContactDTO struct {
	Status  string `json:"status"`
	Name    string `json:"name"`
	Checked int64  `json:"checked"`
	Moved   bool   `json:"moved"`
}

func (a *App) NamesState() (NamesStateDTO, error) { return NamesStateDTO{}, nil }

func (a *App) NamesClaim(name string, findable bool) (NamesAnswerDTO, error) {
	return NamesAnswerDTO{}, api.ErrV2NotBuilt
}

func (a *App) NamesSetFindable(on bool) (NamesAnswerDTO, error) {
	return NamesAnswerDTO{}, api.ErrV2NotBuilt
}

func (a *App) NamesRelease() (NamesAnswerDTO, error) { return NamesAnswerDTO{}, api.ErrV2NotBuilt }

func (a *App) NamesSearch(prefix string) (NamesFoundDTO, error) {
	return NamesFoundDTO{}, api.ErrV2NotBuilt
}

func (a *App) NamesAdd(name string, consent, newKey bool) (NamesAddedDTO, error) {
	return NamesAddedDTO{}, api.ErrV2NotBuilt
}

func (a *App) NamesOfContact(peerID string) (NamesContactDTO, error) {
	return NamesContactDTO{}, api.ErrV2NotBuilt
}

func (a *App) NamesCheckContact(peerID string) (NamesContactDTO, error) {
	return NamesContactDTO{}, api.ErrV2NotBuilt
}

func (a *App) NamesSetWeekly(on bool) error { return api.ErrV2NotBuilt }
