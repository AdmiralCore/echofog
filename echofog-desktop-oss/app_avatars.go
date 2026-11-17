package main

import (
	api "github.com/echofog/echofog-core/pkg/api/node"
)

// The pose set of a member of a group (MSG-AVA-1): the pictures that other members' screens switch between while the
// member speaks. Every call goes to the node; the set exists only at protocol 2. Nothing from sound goes through here.

// GroupAvatars is the pose sets of the members of a group that have one.
func (a *App) GroupAvatars(groupID string) ([]api.AvatarSetDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.GroupAvatars(groupID)
}

// GroupAvatarPose sets one pose (slot 0..5) of this member ("" takes it away).
func (a *App) GroupAvatarPose(groupID string, slot int, imageBase64 string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.GroupAvatarPose(groupID, slot, imageBase64)
}
