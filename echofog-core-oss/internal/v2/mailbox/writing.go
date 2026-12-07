package mailbox

// The blob of a deposit is the long write of the store, and it is done without Server.mu, so that a
// slow one holds up nobody else (services.md §5.1: a forwarding relay waits only so long). Its
// place is held in writing, which readers of the queue pass by, until the deposit is counted under
// the lock or dropped. A deposit is checked before the write and again after it: the limits and the
// quotas are charged only under the lock, by the second check.

// writtenItem is a deposit whose blob is in the store and which is not counted yet.
type writtenItem struct {
	id     []byte
	stored int64
	kept   bool // counted: set under Server.mu together with the end of the mark in writing
}

// dropUnkept takes back the blob of a deposit that was not counted.
func (s *Server) dropUnkept(q []byte, w *writtenItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.kept {
		return
	}
	key := itemKey(q, w.id)
	s.drop("an uncounted blob stays", key)
	delete(s.writing, string(key))
}

// lockBody serialises the forwarded deposits of one sealed body and returns the unlock.
func (s *Server) lockBody(body string) func() {
	for {
		s.fwdMu.Lock()
		held, busy := s.fwdBusy[body]
		if !busy {
			done := make(chan struct{})
			s.fwdBusy[body] = done
			s.fwdMu.Unlock()
			return func() {
				s.fwdMu.Lock()
				delete(s.fwdBusy, body)
				s.fwdMu.Unlock()
				close(done)
			}
		}
		s.fwdMu.Unlock()
		<-held
	}
}
