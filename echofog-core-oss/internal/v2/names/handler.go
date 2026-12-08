package names

import (
	"context"
	"crypto/rand"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/frame"
	pb "github.com/echofog/echofog-core/internal/v2/names/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

const (
	helloTimeout = 10 * time.Second
	puzzleLife   = 2 * time.Minute

	maxStreams = 256
	// sessionMemory is how long a session is remembered to have had its one request; maxSessions
	// bounds the memory.
	sessionMemory = time.Hour
	maxSessions   = 1 << 16
)

// Stream is the part of a mux stream the handler needs.
type Stream interface {
	ReadFrame() (frame.Frame, error)
	WriteFrame(typ uint64, flags byte, payload []byte) error
	SetReadDeadline(time.Time) error
	CloseWrite() error
	Reset(code uint64)
}

type streams struct {
	mu     sync.Mutex
	open   int
	served map[[16]byte]bool
	order  []seen // the same sessions, the oldest first
}

type seen struct {
	sid [16]byte
	at  time.Time
}

func (s *streams) forget() {
	delete(s.served, s.order[0].sid)
	s.order = s.order[1:]
}

func (s *streams) enter(sid [16]byte) (code uint64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for len(s.order) > 0 && now.Sub(s.order[0].at) > sessionMemory {
		s.forget()
	}
	if s.served[sid] {
		return frame.CodeRefused, false
	}
	if s.open >= maxStreams {
		return frame.CodeOverloaded, false
	}
	if s.served == nil {
		s.served = map[[16]byte]bool{}
	}
	// A session costs nothing to open, so a full memory forgets the oldest and refuses nobody.
	for len(s.order) >= maxSessions {
		s.forget()
	}
	s.served[sid] = true
	s.order = append(s.order, seen{sid: sid, at: now})
	s.open++
	return 0, true
}

func (s *streams) leave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open--
}

func decode(b []byte, m proto.Message) bool {
	return objects.CheckCanonical(b, m.ProtoReflect().Descriptor()) == nil && proto.Unmarshal(b, m) == nil
}

// Handle serves one names/1 stream: HELLO, its puzzle, one request and its answer. A session has
// one such stream (names.md §6).
func (s *Server) Handle(ctx context.Context, sid [16]byte, st Stream) {
	code, ok := s.streams.enter(sid)
	if !ok {
		st.Reset(code)
		return
	}
	defer s.streams.leave()
	if l, ok := st.(interface{ SetLimiter(frame.Limiter) }); ok {
		l.SetLimiter(Spec().Versions[Version].Limiter())
	}

	// deadlines are of the system clock: the mux compares them with it
	_ = st.SetReadDeadline(time.Now().Add(helloTimeout))
	f, err := st.ReadFrame()
	hello := &pb.Hello{}
	if err != nil || ctx.Err() != nil {
		st.Reset(frame.CodeTimeout)
		return
	}
	if f.Type != TypeHello || !decode(f.Payload, hello) {
		st.Reset(frame.CodeProtocolViolation)
		return
	}
	var bits uint32
	var want uint64
	switch hello.GetPurpose() {
	case PurposeClaim:
		bits, want = s.ClaimBits(), TypeClaim
	case PurposeLookup:
		bits, want = min(lookupBits, s.cfg.MaxBits), TypeLookup
	case PurposeSearch:
		bits, want = min(searchBits, s.cfg.MaxBits), TypeSearch
	default:
		st.Reset(frame.CodeProtocolViolation)
		return
	}
	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		st.Reset(frame.CodeInternal)
		return
	}
	if !send(st, TypePuzzle, &pb.Puzzle{Req: hello.GetReq(), Challenge: challenge, Bits: bits}) {
		return
	}

	_ = st.SetReadDeadline(time.Now().Add(puzzleLife))
	f, err = st.ReadFrame()
	if err != nil || ctx.Err() != nil {
		st.Reset(frame.CodeTimeout)
		return
	}
	if f.Type != want || !s.answer(st, f, challenge, bits) {
		st.Reset(frame.CodeProtocolViolation)
		return
	}
	if st.CloseWrite() != nil {
		return
	}
	// the asker closes; nothing more is read from it
	_ = st.SetReadDeadline(time.Now().Add(helloTimeout))
	if _, err := st.ReadFrame(); err == nil {
		st.Reset(frame.CodeProtocolViolation)
	}
}

// answer serves the request of a puzzle; false: the frame is not one.
func (s *Server) answer(st Stream, f frame.Frame, challenge []byte, bits uint32) bool {
	switch f.Type {
	case TypeClaim:
		m := &pb.Claim{}
		if !decode(f.Payload, m) {
			return false
		}
		a := Answer{Status: StatusPuzzle}
		// the cheapest check first: a claim is only looked into once some work was done
		if Solved(challenge, m.GetClaim(), m.GetSolution(), min(renewalBits, bits)) &&
			Solved(challenge, m.GetClaim(), m.GetSolution(), min(s.BitsFor(m.GetClaim()), bits)) {
			a = s.Claim(m.GetClaim())
		}
		send(st, TypeResult, &pb.Result{Req: m.GetReq(), Status: a.Status, RetryAt: a.RetryAt, Record: a.Record})
	case TypeLookup:
		m := &pb.Lookup{}
		if !decode(f.Payload, m) {
			return false
		}
		a := Answer{Status: StatusPuzzle}
		if Solved(challenge, []byte(m.GetName()), m.GetSolution(), bits) {
			a = s.Lookup(m.GetName())
		}
		send(st, TypeRecord, &pb.Record{Req: m.GetReq(), Record: a.Record, Status: a.Status, RetryAt: a.RetryAt})
	case TypeSearch:
		m := &pb.Search{}
		if !decode(f.Payload, m) {
			return false
		}
		found := Found{Status: StatusPuzzle}
		if Solved(challenge, []byte(m.GetPrefix()), m.GetSolution(), bits) {
			found = s.Search(m.GetPrefix())
		}
		send(st, TypeFound, &pb.Found{Req: m.GetReq(), Names: found.Names, More: found.More, Status: found.Status, RetryAt: found.RetryAt})
	}
	return true
}

func send(st Stream, typ uint64, m proto.Message) bool {
	b, err := objects.Marshal(m)
	if err != nil {
		st.Reset(frame.CodeInternal)
		return false
	}
	return st.WriteFrame(typ, 0, b) == nil
}
