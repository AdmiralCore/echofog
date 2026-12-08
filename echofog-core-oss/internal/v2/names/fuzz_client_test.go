package names

import (
	"context"
	"io"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/frame"
	pb "github.com/echofog/echofog-core/internal/v2/names/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// answering is a name server that says whatever the input holds.
type answering struct {
	puzzle, answer []byte
	typ            uint64
	reads          int
}

func (s *answering) Open(context.Context, ServerLine) (Stream, func(), error) {
	c := *s
	return &c, func() {}, nil
}

func (s *answering) ReadFrame() (frame.Frame, error) {
	s.reads++
	switch s.reads {
	case 1:
		return frame.Frame{Type: TypePuzzle, Payload: s.puzzle}, nil
	case 2:
		return frame.Frame{Type: s.typ, Payload: s.answer}, nil
	}
	return frame.Frame{}, io.EOF
}

func (s *answering) WriteFrame(uint64, byte, []byte) error { return nil }
func (s *answering) SetReadDeadline(time.Time) error       { return nil }
func (s *answering) CloseWrite() error                     { return nil }
func (s *answering) Reset(uint64)                          {}

// FuzzServerAnswers: the puzzle and the answer of a name server, for a lookup, a search and a claim.
func FuzzServerAnswers(f *testing.F) {
	w := newWorld(f)
	account := signerOf(f, "alice")
	claim, err := SealClaim(account, w.body("alice"))
	if err != nil {
		f.Fatal(err)
	}
	record, err := SealRecord(w.key, claim, 1, w.now)
	if err != nil {
		f.Fatal(err)
	}
	marshal := func(m proto.Message) []byte {
		b, err := objects.Marshal(m)
		if err != nil {
			f.Fatal(err)
		}
		return b
	}
	puzzle := marshal(&pb.Puzzle{Req: 1, Challenge: make([]byte, 32), Bits: 1})
	f.Add(puzzle, uint64(TypeRecord), marshal(&pb.Record{Req: 2, Record: record, Status: StatusOK}))
	f.Add(puzzle, uint64(TypeFound), marshal(&pb.Found{Req: 2, Names: []string{"alice"}, Status: StatusOK}))
	f.Add(puzzle, uint64(TypeResult), marshal(&pb.Result{Req: 2, Status: StatusOK, Record: record}))
	f.Fuzz(func(t *testing.T, puzzle []byte, typ uint64, answer []byte) {
		p := &pb.Puzzle{}
		// the work of a hard puzzle is the cost of the client, not what is looked for here
		if proto.Unmarshal(puzzle, p) == nil && p.GetBits() > 8 && p.GetBits() <= maxBitsTaken {
			t.Skip()
		}
		net := &answering{puzzle: puzzle, typ: typ, answer: answer}
		c := NewClient(ClientConfig{
			Net: net, KV: newKV(), Now: func() time.Time { return w.now },
			Servers: func() []ServerLine { return []ServerLine{{Key: w.key.Public(), Device: w.device, Primary: true}} },
			IsRelay: func([32]byte) bool { return true },
		})
		ctx := context.Background()
		if who, err := c.Lookup(ctx, "alice"); err == nil && (who.Name != "alice" || len(who.Account) == 0) {
			t.Fatalf("a person without a name or an account: %+v", who)
		}
		if names, _, err := c.Search(ctx, "ali"); err == nil && len(names) > searchResults {
			t.Fatalf("%d names", len(names))
		}
		_, _ = c.Send(ctx, account, Wish{Name: "alice"})
	})
}

// FuzzParseList: the `#names` lines of the signed list.
func FuzzParseList(f *testing.F) {
	k := signerOf(f, "names")
	f.Add("#names v=1 key=AA device=AA role=primary\n")
	two := listLine(k, [32]byte{1}, "primary") + "\n" + listLine(k, [32]byte{2}, "copy") + "\n"
	if len(ParseList(two)) != 2 {
		f.Fatalf("the seed with node= is not read: %q", two)
	}
	f.Add(two)
	f.Add("#names v=1 key=AA device=AA node=AA role=primary\n")
	f.Fuzz(func(t *testing.T, text string) {
		if got := ParseList(text); len(got) > maxServers {
			t.Fatalf("%d servers", len(got))
		}
	})
}
