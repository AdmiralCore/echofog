package node

import "github.com/echofog/echofog-core/internal/v2/objects"

// RedialCandidates returns the cards the connection keeper may dial while no live session
// remains: the newest cards of the card book first, then the entries of the DHT routing table,
// without duplicates. It is read-only and never changes the tables.
//
// The routing table is asked for the entries closest to this device: for a table of a few dozen
// nodes that is every entry, and for a full one it is the part a new dial is most likely to reach.
func (r *Runtime) RedialCandidates(limit int) []*objects.Card {
	if r == nil || limit <= 0 {
		return nil
	}
	out := make([]*objects.Card, 0, limit)
	seen := make(map[[32]byte]bool, limit)
	add := func(c *objects.Card) {
		if c == nil || len(out) >= limit || seen[c.DeviceID] {
			return
		}
		seen[c.DeviceID] = true
		out = append(out, c)
	}
	if r.cardBook != nil {
		for _, c := range r.cardBook.LatestCards(limit) {
			add(c)
		}
	}
	if tbl := r.RoutingTable(); tbl != nil {
		self := r.Self()
		for _, c := range tbl.Closest([32]byte(self.DeviceID), limit) {
			add(c)
		}
	}
	return out
}
