package node

import (
	"errors"

	"github.com/echofog/echofog-core/internal/v2/entrymem"
	"github.com/echofog/echofog-core/pkg/api/v2api"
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

// memory is the one memory of reached nodes of this stack.
func (s *v2Stack) memory() *entrymem.Memory {
	s.memOnce.Do(func() {
		if s.rt != nil {
			s.mem = v2api.OpenEntryMemory(s.rt)
		}
	})
	return s.mem
}

// entry is the entry service of this stack, over its runtime, list and profile directory.
func (s *v2Stack) entry() *v2Entry {
	return v2api.NewEntry(v2api.EntryConfig{Runtime: s.rt, Boot: s.boot, Log: s.log, Host: v2FileHost{dir: s.dir}, Dir: s.dir, Deliver: &s.bootMu, Memory: s.memory()})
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
	return v2api.NewEntry(v2api.EntryConfig{Host: v2FileHost{dir: n.v2Dir()}})
}
