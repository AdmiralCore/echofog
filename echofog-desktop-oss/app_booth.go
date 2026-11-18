package main

// The photo booth of a call (echofog-core-oss/docs/protocol/v2/photobooth.md, MSG-BOOTH-1). The screen makes the
// picture from the tiles it holds; these are the calls that ask the room first, save the picture, export it and
// send it to a chat as an ordinary file. The room's switch is read in the core: a refused BoothSnap leaves nothing
// to save.

// BoothSnap asks the room for a snapshot of this many tiles (1 to 36) and tells the call. Call it before the
// picture is made; an error means the room has the booth off, a snapshot was taken less than ten seconds ago, or
// the call is not a group's.
func (a *App) BoothSnap(group, room, callID string, tiles int) error {
	n, err := a.rewindAPI()
	if err != nil {
		return err
	}
	return n.BoothSnap(group, room, callID, tiles)
}

// BoothSavePNG writes the picture (a PNG, base64) after a granted BoothSnap and returns its path.
func (a *App) BoothSavePNG(b64 string) (string, error) {
	n, err := a.rewindAPI()
	if err != nil {
		return "", err
	}
	return n.BoothSavePNG(b64)
}

// ExportBooth copies a picture into the folder of received files and returns where it went.
func (a *App) ExportBooth(path string) (string, error) {
	n, err := a.rewindAPI()
	if err != nil {
		return "", err
	}
	return n.ExportBooth(path)
}

// SendBoothToChat offers a picture to a chat as an ordinary file; "dm" with the contact's key, or "group" with the
// group's ID.
func (a *App) SendBoothToChat(kind, id, path string) error {
	n, err := a.rewindAPI()
	if err != nil {
		return err
	}
	return n.SendBoothToChat(kind, id, path)
}

// DiscardBooth removes a picture that was not sent.
func (a *App) DiscardBooth(path string) error {
	n, err := a.rewindAPI()
	if err != nil {
		return err
	}
	return n.DiscardBooth(path)
}
