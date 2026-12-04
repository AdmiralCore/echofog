package chatcrypto

// PersistFunc stores the plaintext of the letter id from device. It is called before the ratchet
// state that opened the letter is saved, so that the text cannot be lost between the two; an error
// leaves the state as it was.
type PersistFunc func(device, id, plain []byte) error
