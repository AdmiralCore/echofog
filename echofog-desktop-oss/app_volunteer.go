package main

import (
	api "github.com/echofog/echofog-core/pkg/api/node"
)

// GetVolunteer reports the voluntary mail server of protocol 2.
func (a *App) GetVolunteer() (api.VolunteerStatus, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.VolunteerStatus{}, errNodeNotStarted
	}
	return nodeAPI.GetVolunteer()
}

// CheckVolunteer runs the self-check; alwaysOn is the person's word that the computer stays on.
func (a *App) CheckVolunteer(alwaysOn bool) (api.VolunteerStatus, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.VolunteerStatus{}, errNodeNotStarted
	}
	return nodeAPI.CheckVolunteer(alwaysOn)
}

// SetVolunteer turns the mail server on or off with the owner's caps in MB (0: as it is).
func (a *App) SetVolunteer(on bool, diskMB, trafficMB int) (api.VolunteerStatus, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.VolunteerStatus{}, errNodeNotStarted
	}
	return nodeAPI.SetVolunteer(on, diskMB, trafficMB)
}
