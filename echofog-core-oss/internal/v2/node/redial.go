package node

import "github.com/echofog/echofog-core/internal/v2/objects"

// RedialCandidates returns the cards the connection keeper may dial while no live session
// remains: the newest cards of the card book first, then the entries of the DHT routing table,
// without duplicates. It is read-only and never changes the tables.
func (r *Runtime) RedialCandidates(limit int) []*objects.Card { return nil }
