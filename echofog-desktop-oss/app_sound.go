package main

import api "github.com/echofog/echofog-core/pkg/api/node"

// ChatSounds is the sounds of a group's reactions: emoji, base64 of an Ogg Opus file, length in ms.
func (a *App) ChatSounds(ref api.ChatRef) ([]api.SoundDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.ChatSounds(ref)
}

// ChatSoundSet sets the sound of a reaction emoji of a group ("" takes it away); only a manager may.
func (a *App) ChatSoundSet(ref api.ChatRef, emoji, audioBase64 string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ChatSoundSet(ref, emoji, audioBase64)
}
