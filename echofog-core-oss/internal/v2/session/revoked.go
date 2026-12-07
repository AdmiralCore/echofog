package session

import "github.com/echofog/echofog-core/internal/v2/keys"

// Revoked says the account removed the device: the list held of the account is not older than carried (the number of
// the list that came with the device's card or letter, 0 when none did) and does not hold the device. No held list
// removes nobody. This is the one place that decides who is removed.
func (b *CardBook) Revoked(account, device [32]byte, carried uint64) bool {
	dl := b.DeviceList(account)
	if dl == nil || dl.Env.Seq < carried {
		return false
	}
	for _, d := range dl.Devices() {
		if k, err := keys.Parse(d.GetKey()); err == nil && k.ID() == device {
			return false
		}
	}
	return true
}

// SetOnList sets what is told, after the book took something of an account, that its device list may have changed.
func (b *CardBook) SetOnList(f func(account [32]byte)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onList = f
}

func (b *CardBook) listTaken(account [32]byte) {
	b.mu.Lock()
	f := b.onList
	b.mu.Unlock()
	if f != nil {
		f(account)
	}
}
