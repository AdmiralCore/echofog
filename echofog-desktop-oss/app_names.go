package main

import api "github.com/echofog/echofog-core/pkg/api/node"

// User names (echofog-core-oss/docs/protocol/v2/names.md): the window calls the core. The types and what their
// statuses mean are the core's (pkg/api/node). Times are unix seconds.

// namesCore is what the window asks of the node about names.
type namesCore interface {
	NamesState() (api.NamesStateDTO, error)
	NamesClaim(name string, findable bool) (api.NamesAnswerDTO, error)
	NamesSetFindable(on bool) (api.NamesAnswerDTO, error)
	NamesRelease() (api.NamesAnswerDTO, error)
	NamesSearch(prefix string) (api.NamesFoundDTO, error)
	NamesAdd(name string, consent, newKey bool) (api.NamesAddedDTO, error)
	NamesOfContact(peerID string) (api.NamesContactDTO, error)
	NamesCheckContact(peerID string) (api.NamesContactDTO, error)
	NamesSetWeekly(on bool) error
}

func (a *App) namesNode() (namesCore, error) {
	if a.names != nil {
		return a.names, nil
	}
	if nodeAPI := a.getAPI(); nodeAPI != nil {
		return nodeAPI, nil
	}
	return nil, errNodeNotStarted
}

// NamesState says that names are not available before the node runs, so the window shows nothing of them.
func (a *App) NamesState() (api.NamesStateDTO, error) {
	core, err := a.namesNode()
	if err != nil {
		return api.NamesStateDTO{}, nil
	}
	return core.NamesState()
}

func (a *App) NamesClaim(name string, findable bool) (api.NamesAnswerDTO, error) {
	core, err := a.namesNode()
	if err != nil {
		return api.NamesAnswerDTO{}, err
	}
	return core.NamesClaim(name, findable)
}

func (a *App) NamesSetFindable(on bool) (api.NamesAnswerDTO, error) {
	core, err := a.namesNode()
	if err != nil {
		return api.NamesAnswerDTO{}, err
	}
	return core.NamesSetFindable(on)
}

func (a *App) NamesRelease() (api.NamesAnswerDTO, error) {
	core, err := a.namesNode()
	if err != nil {
		return api.NamesAnswerDTO{}, err
	}
	return core.NamesRelease()
}

func (a *App) NamesSearch(prefix string) (api.NamesFoundDTO, error) {
	core, err := a.namesNode()
	if err != nil {
		return api.NamesFoundDTO{}, err
	}
	return core.NamesSearch(prefix)
}

func (a *App) NamesAdd(name string, consent, newKey bool) (api.NamesAddedDTO, error) {
	core, err := a.namesNode()
	if err != nil {
		return api.NamesAddedDTO{}, err
	}
	return core.NamesAdd(name, consent, newKey)
}

func (a *App) NamesOfContact(peerID string) (api.NamesContactDTO, error) {
	core, err := a.namesNode()
	if err != nil {
		return api.NamesContactDTO{}, err
	}
	return core.NamesOfContact(peerID)
}

func (a *App) NamesCheckContact(peerID string) (api.NamesContactDTO, error) {
	core, err := a.namesNode()
	if err != nil {
		return api.NamesContactDTO{}, err
	}
	return core.NamesCheckContact(peerID)
}

func (a *App) NamesSetWeekly(on bool) error {
	core, err := a.namesNode()
	if err != nil {
		return err
	}
	return core.NamesSetWeekly(on)
}
