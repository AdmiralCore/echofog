package main

// Whisper in a voice room (MSG-VWHISPER-1): the press on an avatar.

// StartWhisper starts a whisper to a member of the call (its call peer ID). The room's microphone is silent
// until StopWhisper, the 60 s limit, or the target leaves.
func (a *App) StartWhisper(peer string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.StartWhisper(peer)
}

// StopWhisper ends the whisper; the room's microphone returns at once.
func (a *App) StopWhisper() error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.StopWhisper()
}

// SetWhisperLine tells the core whether the page negotiated the whisper line of the bridge.
func (a *App) SetWhisperLine(ok bool) {
	if n := a.getAPI(); n != nil {
		n.SetWhisperLine(ok)
	}
}

// WhisperActive says whether this node is whispering now.
func (a *App) WhisperActive() bool {
	n := a.getAPI()
	return n != nil && n.WhisperActive()
}

// WhisperAvailable says whether whisper works here.
func (a *App) WhisperAvailable() bool {
	n := a.getAPI()
	return n != nil && n.WhisperAvailable()
}

// SetWhisperReceiveState tells the core what the screen knows: whether a screen is shared with system sound,
// how that sound keeps the app's own audio out, and whether this node is deafened.
func (a *App) SetWhisperReceiveState(sharingSound bool, guard string, deafened bool) {
	if n := a.getAPI(); n != nil {
		n.SetWhisperReceiveState(sharingSound, guard, deafened)
	}
}
