package main

import api "github.com/echofog/echofog-core/pkg/api/node"

// User names (echofog-core-oss/docs/protocol/v2/names.md): the window calls the core. The types and what their
// statuses mean are the core's (pkg/api/node). Times are unix seconds.

// NamesState says that names are not available before the node runs, so the window shows nothing of them.
func (a *App) NamesState() (api.NamesStateDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.NamesStateDTO{}, nil
	}
	return nodeAPI.NamesState()
}

func (a *App) NamesClaim(name string, findable bool) (api.NamesAnswerDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.NamesAnswerDTO{}, errNodeNotStarted
	}
	return nodeAPI.NamesClaim(name, findable)
}

func (a *App) NamesSetFindable(on bool) (api.NamesAnswerDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.NamesAnswerDTO{}, errNodeNotStarted
	}
	return nodeAPI.NamesSetFindable(on)
}

func (a *App) NamesRelease() (api.NamesAnswerDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.NamesAnswerDTO{}, errNodeNotStarted
	}
	return nodeAPI.NamesRelease()
}

func (a *App) NamesSearch(prefix string) (api.NamesFoundDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.NamesFoundDTO{}, errNodeNotStarted
	}
	return nodeAPI.NamesSearch(prefix)
}

func (a *App) NamesAdd(name string, consent, newKey bool) (api.NamesAddedDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.NamesAddedDTO{}, errNodeNotStarted
	}
	return nodeAPI.NamesAdd(name, consent, newKey)
}

func (a *App) NamesOfContact(peerID string) (api.NamesContactDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.NamesContactDTO{}, errNodeNotStarted
	}
	return nodeAPI.NamesOfContact(peerID)
}

func (a *App) NamesCheckContact(peerID string) (api.NamesContactDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.NamesContactDTO{}, errNodeNotStarted
	}
	return nodeAPI.NamesCheckContact(peerID)
}

func (a *App) NamesSetWeekly(on bool) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errNodeNotStarted
	}
	return nodeAPI.NamesSetWeekly(on)
}
