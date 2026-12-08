package chat

import (
	"time"
)

// A recipient reached through a mailbox says nothing of an envelope it cannot open: the relay is told to drop it and
// the sender waits. Once the talk has gone on past a letter, the key of its envelope may be gone, so the sender judges
// from what it already gets and seals the letter anew (services.md 4.4).
const (
	// overtakeWait is left for the receipt of a letter after the receipt of a later one: one fetch may answer in any
	// order, and another anchor is read a little later.
	overtakeWait = 10 * time.Minute
	// silentFor is how old an envelope must be to be made anew when no later letter shows the way, and the device has
	// been heard from since.
	silentFor = 24 * time.Hour
	// maxOvertaken bounds the envelopes made anew for one account in overtakeWindow.
	maxOvertaken   = 32
	overtakeWindow = time.Hour
	// maxWords bounds the devices whose last word is remembered.
	maxWords = 1024
)

type overtakeRate struct {
	since time.Time
	n     int
}

// resealableLocked says whether another envelope may be made for the item: a letter or a page that its recipient
// confirms, over a session that exists, not yet made anew too often. s.mu is held.
func (s *Service) resealableLocked(it *item) bool {
	return !it.Init && !it.Control && !it.Receipt && !it.Recovery && !it.Call && it.To != s.cfg.Self.Node &&
		it.Resealed < maxReseals
}

// passed notes that device has confirmed the letter numbered seq: what was sealed for it before and still lies in the
// mailbox may have been overtaken.
func (s *Service) passed(node, device [32]byte, seq uint64) {
	now := s.cfg.Now().UnixNano()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.items {
		if it.To != node || it.Device != device || it.State != StateMailbox || it.Passed != 0 ||
			seq <= max(it.Seq, it.SealSeq) || !s.resealableLocked(it) {
			continue
		}
		it.Passed = now
		it.Next = min(it.Next, now+int64(overtakeWait))
		s.persistOrLog(it)
	}
}

// wordLocked notes that a letter of device has opened. s.mu is held.
func (s *Service) wordLocked(device [32]byte) {
	if _, ok := s.lastWord[device]; !ok && len(s.lastWord) >= maxWords {
		for k := range s.lastWord {
			delete(s.lastWord, k)
			break
		}
	}
	s.lastWord[device] = s.cfg.Now().UnixNano()
}

// overtaken drops the envelope of a letter in the mailbox that the talk has gone past, so that it is made anew under
// the same ID: a recipient who did take it shows it once. Only what the recipient itself said leads here.
func (s *Service) overtaken(it *item) {
	now := s.cfg.Now()
	s.mu.Lock()
	// past the term of the first deposit nothing is made anew: the recipient may have forgotten what it took
	if it.State != StateMailbox || len(it.Env) == 0 || !s.resealableLocked(it) || now.Sub(time.Unix(it.Since, 0)) >= mailboxFor {
		s.mu.Unlock()
		return
	}
	later := it.Passed != 0 && now.UnixNano()-it.Passed >= int64(overtakeWait)
	silent := it.Sealed != 0 && now.UnixNano()-it.Sealed >= int64(silentFor) && s.lastWord[it.Device] > it.Sealed
	if !later && !silent {
		s.mu.Unlock()
		return
	}
	r := s.resealRate[it.To]
	if now.Sub(r.since) >= overtakeWindow {
		r = overtakeRate{since: now}
	}
	if r.n >= maxOvertaken {
		s.mu.Unlock()
		return
	}
	r.n++
	s.resealRate[it.To] = r
	it.Env, it.Passed, it.SealSeq = nil, 0, s.seq
	it.Resealed++
	attempt := it.Resealed
	s.resizeLocked(it)
	s.persistOrLog(it)
	s.mu.Unlock()
	s.dlOut(it, "resealed", "mailbox", "resealed-after-overtake", "attempt", attempt)
}
