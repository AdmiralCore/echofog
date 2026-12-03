package bootstrap

import "errors"

// Limits of the nodes that came with links (bootstrap-list.md section 5).
const (
	LinkLineMax = 512
	LinkedMax   = 8
)

// LinkLine checks the entry line of a join link.
func LinkLine(line string) (Entry, error) { return Entry{}, errors.New("bootstrap: not implemented") }

// AddFromLink stores the entry line of a redeemed link beside the other entries.
func (m *Manager) AddFromLink(line string) (Entry, bool, error) { return Entry{}, false, nil }

// Linked returns the nodes that came with links, oldest first.
func (m *Manager) Linked() []Origin { return nil }

// ShareLine is the entry line a new link of this node carries, or "".
func (m *Manager) ShareLine() string { return "" }
