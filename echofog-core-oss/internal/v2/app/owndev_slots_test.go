package app_test

import "github.com/echofog/echofog-core/internal/v2/convsync"

// ownSlots are the own-device wires of the nodes of a chat pair, by their place in it.
type ownSlots map[int]convsync.Own

func (s ownSlots) of(i int) convsync.Own { return s[i] }

var chatPairOwn ownSlots
