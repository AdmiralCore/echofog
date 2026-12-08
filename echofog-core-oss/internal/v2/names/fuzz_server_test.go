package names

import (
	"context"
	"io"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/keys"
	pb "github.com/echofog/echofog-core/internal/v2/names/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// FuzzNameObjects: claims, records and removals are bytes of other people.
func FuzzNameObjects(f *testing.F) {
	w := newWorld(f)
	claim := w.seal("alice", w.body("alice"))
	record, err := SealRecord(w.key, claim, 1, w.now)
	if err != nil {
		f.Fatal(err)
	}
	removal, err := SealRemoval(w.key, "alice", w.now)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(claim)
	f.Add(record)
	f.Add(removal)
	f.Add(claim[:len(claim)/2])
	trusted := []keys.AKey{w.key.Public()}
	f.Fuzz(func(t *testing.T, raw []byte) {
		_, _ = OpenClaim(raw)
		if r, err := OpenRecord(raw, trusted, w.now); err == nil && r.Claim == nil {
			t.Fatal("a record without a claim")
		}
		_, _, _ = OpenRemoval(raw, trusted, w.now)
	})
}

// scripted is a stream that says the HELLO and then one request, with the puzzle solved for it.
type scripted struct {
	hello, req []byte
	typ        uint64
	puzzle     pb.Puzzle
	reads      int
}

func (s *scripted) ReadFrame() (frame.Frame, error) {
	s.reads++
	switch s.reads {
	case 1:
		return frame.Frame{Type: TypeHello, Payload: s.hello}, nil
	case 2:
		return frame.Frame{Type: s.typ, Payload: s.solved()}, nil
	}
	return frame.Frame{}, io.EOF
}

func (s *scripted) solved() []byte {
	solve := func(work []byte) []byte { return Solve(s.puzzle.GetChallenge(), work, s.puzzle.GetBits()) }
	var m proto.Message
	switch s.typ {
	case TypeClaim:
		c := &pb.Claim{}
		if !decode(s.req, c) {
			return s.req
		}
		c.Solution, m = solve(c.GetClaim()), c
	case TypeLookup:
		l := &pb.Lookup{}
		if !decode(s.req, l) {
			return s.req
		}
		l.Solution, m = solve([]byte(l.GetName())), l
	case TypeSearch:
		q := &pb.Search{}
		if !decode(s.req, q) {
			return s.req
		}
		q.Solution, m = solve([]byte(q.GetPrefix())), q
	default:
		return s.req
	}
	b, err := objects.Marshal(m)
	if err != nil {
		return s.req
	}
	return b
}

func (s *scripted) WriteFrame(typ uint64, _ byte, payload []byte) error {
	if typ == TypePuzzle {
		_ = proto.Unmarshal(payload, &s.puzzle)
	}
	return nil
}

func (s *scripted) SetReadDeadline(time.Time) error { return nil }
func (s *scripted) CloseWrite() error               { return nil }
func (s *scripted) Reset(uint64)                    {}

// FuzzHandle: one names/1 stream of a stranger, up to the request behind the puzzle.
func FuzzHandle(f *testing.F) {
	w := newWorld(f, func(c *Config) { c.MaxBits = 1 })
	add := func(purpose uint32, typ uint64, m proto.Message) {
		h, err := objects.Marshal(&pb.Hello{Req: 1, Purpose: purpose})
		if err != nil {
			f.Fatal(err)
		}
		r, err := objects.Marshal(m)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(h, typ, r)
	}
	add(PurposeClaim, TypeClaim, &pb.Claim{Req: 2, Claim: w.seal("alice", w.body("alice"))})
	add(PurposeLookup, TypeLookup, &pb.Lookup{Req: 2, Name: "alice"})
	add(PurposeSearch, TypeSearch, &pb.Search{Req: 2, Prefix: "ali"})
	f.Fuzz(func(t *testing.T, hello []byte, typ uint64, req []byte) {
		// a session has one stream and the memory of sessions is bounded: forget it between inputs
		w.srv.streams = streams{}
		w.pass(time.Second)
		w.srv.Handle(context.Background(), [16]byte{1}, &scripted{hello: hello, typ: typ, req: req})
	})
}
