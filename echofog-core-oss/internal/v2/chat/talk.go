package chat

import (
	"encoding/hex"
	"encoding/json"
	"time"
)

// With whom there were letters, and for whom letters wait. The node asks when it chooses whom to
// call back after a change of its network (node/netcalls.go).
const (
	// talkKey is the one record of the talk: the accounts are inside its value, not in keys.
	talkKey = "talk"
	// talkLife is how long a talk is kept; maxTalked accounts at most, the latest.
	talkLife  = 30 * 24 * time.Hour
	maxTalked = 512
	// talkWrite is how stale the kept time of a talk may get before it is written again.
	talkWrite = time.Hour
)

// Waiting are the accounts letters wait for: messages of a person that are not delivered yet.
// Receipts, signals and the wires of other services are none.
func (s *Service) Waiting() map[[32]byte]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[[32]byte]bool{}
	for _, it := range s.items {
		if it.active() && !it.Control && !it.Receipt && !it.Wire {
			out[it.To] = true
		}
	}
	return out
}

// Talked are the accounts there were letters with, in either direction, and when the last one was,
// to the hour: it is not written with every letter.
func (s *Service) Talked() map[[32]byte]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[[32]byte]time.Time, len(s.talked))
	for account, at := range s.talked {
		out[account] = time.Unix(at, 0)
	}
	return out
}

// talkLocked notes a letter with the account. s.mu is held.
func (s *Service) talkLocked(account [32]byte) {
	now := s.cfg.Now()
	if at, known := s.talked[account]; known && now.Sub(time.Unix(at, 0)) < talkWrite {
		return
	}
	s.talked[account] = now.Unix()
	for len(s.talked) > maxTalked {
		var oldest [32]byte
		var oldestAt int64
		first := true
		for k, at := range s.talked {
			if first || at < oldestAt {
				oldest, oldestAt, first = k, at, false
			}
		}
		delete(s.talked, oldest)
	}
	kept := make(map[string]int64, len(s.talked))
	for k, at := range s.talked {
		if now.Sub(time.Unix(at, 0)) > talkLife {
			delete(s.talked, k)
			continue
		}
		kept[hex.EncodeToString(k[:])] = at
	}
	if raw, err := json.Marshal(kept); err == nil {
		_ = s.cfg.Store.Put([]byte(talkKey), raw) // lost, it costs an order of calls, no more
	}
}

// loadTalk reads the record; one that cannot be read is nothing to go by, not an error.
func (s *Service) loadTalk() {
	raw, err := s.cfg.Store.Get([]byte(talkKey))
	if err != nil {
		return
	}
	var kept map[string]int64
	if json.Unmarshal(raw, &kept) != nil {
		return
	}
	for k, at := range kept {
		b, err := hex.DecodeString(k)
		if err != nil || len(b) != 32 || len(s.talked) >= maxTalked {
			continue
		}
		s.talked[[32]byte(b)] = at
	}
}
