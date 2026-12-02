package node

import (
	"errors"
	"sync"
)

// v2FileHost keeps the choices in node.json of the profile's v2 directory.
type v2FileHost struct{ dir string }

func (h v2FileHost) Country() (string, error) {
	if h.dir == "" {
		return "", errors.New("v2 settings: no profile directory")
	}
	set, err := loadV2Settings(h.dir)
	if err != nil {
		return "", err
	}
	return set.Country, nil
}

func (h v2FileHost) KeepCountry(choice string) error {
	return updateV2Settings(h.dir, func(s *v2Settings) { s.Country = choice })
}

// entry is the entry service of this stack, over its runtime, list and profile directory.
func (s *v2Stack) entry() *v2Entry {
	return &v2Entry{rt: s.rt, boot: s.boot, log: s.log, host: v2FileHost{dir: s.dir}, dir: s.dir, deliver: &s.bootMu}
}

// entry is the entry service of the running stack; before the stack runs it is the profile's settings
// alone, so a choice made then is kept for the start.
func (n *NodeApi) entry() *v2Entry {
	n.v2l.Lock()
	s := n.v2s
	n.v2l.Unlock()
	if s != nil {
		return s.entry()
	}
	return &v2Entry{host: v2FileHost{dir: n.v2Dir()}, deliver: &sync.Mutex{}}
}
