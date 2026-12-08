package names

// Queued is the claim the server may keep waiting for the account (names.md §7). It is kept apart
// from the wish: only the server's word ends it — a claim it takes replaces or grants it, a release
// withdraws it. A refused or unheard attempt leaves it as it is.
type Queued struct {
	Name     string
	Findable bool
	// Confirmed: the server answered "queued"; else the claim was sent and nothing came back.
	Confirmed bool
}

// heard is the claim in the queue after the server answered status to a claim of name.
func (q *Queued) heard(name string, findable bool, status string) *Queued {
	switch status {
	case "ok":
		return nil
	case "queued":
		return &Queued{Name: name, Findable: findable, Confirmed: true}
	case "unavailable":
		// it may have arrived; what the server is known to keep is not given up for a maybe
		if q == nil || !q.Confirmed {
			return &Queued{Name: name, Findable: findable}
		}
	}
	return q
}
