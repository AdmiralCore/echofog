package app

import (
	"sort"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// CallName is how this device names the account behind a member of a call, and the picture it shows:
// the alias this person gave the contact, else the name the account published in a space both are in;
// nothing when neither is known. It reads only what the person wrote and what the account signed into
// the logs of the spaces, never what a call says.
func (a *App) CallName(node string) (name string, avatar []byte) {
	if _, ok := nodeOfHex(node); !ok {
		return "", nil
	}
	if b, cv, err := a.groupEnv(); err == nil {
		l := cv.Log()
		ids := b.ids()
		sort.Strings(ids)
		for _, id := range ids {
			g := convlog.Group(id)
			if !l.Participant(g, l.Self()) {
				continue // a space this node left names nobody any more (as spaceProfile)
			}
			for _, m := range l.Members(g) {
				if m.Pub == ([32]byte{}) || nodeHexOfPub(m.Pub) != node {
					continue
				}
				if p, ok := l.MemberProfile(g, m.Peer); ok {
					name, avatar = p.Name, p.Avatar
				}
			}
			if name != "" {
				break
			}
		}
	}
	a.cmu.Lock()
	rec, err := a.loadContact(node)
	a.cmu.Unlock()
	if err == nil && rec.Alias != "" {
		name = rec.Alias
	}
	return name, avatar
}
