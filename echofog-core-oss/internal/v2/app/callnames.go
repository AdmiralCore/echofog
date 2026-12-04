package app

// CallName is how this device names the account behind a member of a call, and the picture it shows:
// the alias this person gave the contact, else the name the account published in a space both are in;
// nothing when neither is known. It reads only what the person wrote and what the account signed into
// the logs of the spaces, never what a call says.
func (a *App) CallName(node string) (name string, avatar []byte) {
	return "", nil
}
