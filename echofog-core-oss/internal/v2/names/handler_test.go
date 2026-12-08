package names

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/frame"
	pb "github.com/echofog/echofog-core/internal/v2/names/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// pipeStream is one end of a names stream as the handler sees it.
type pipeStream struct {
	in    chan frame.Frame
	out   chan frame.Frame
	reset chan uint64
}

func (s *pipeStream) ReadFrame() (frame.Frame, error) {
	f, ok := <-s.in
	if !ok {
		return frame.Frame{}, io.EOF
	}
	return f, nil
}

func (s *pipeStream) WriteFrame(typ uint64, _ byte, payload []byte) error {
	s.out <- frame.Frame{Type: typ, Payload: payload}
	return nil
}

func (s *pipeStream) SetReadDeadline(time.Time) error { return nil }
func (s *pipeStream) CloseWrite() error               { return nil }
func (s *pipeStream) Reset(code uint64)               { s.reset <- code }

type call struct {
	t    *testing.T
	st   *pipeStream
	done chan struct{}
}

func (w *world) open(t *testing.T, sid byte) *call {
	c := &call{t: t, st: &pipeStream{in: make(chan frame.Frame, 4), out: make(chan frame.Frame, 4), reset: make(chan uint64, 1)}, done: make(chan struct{})}
	go func() {
		defer close(c.done)
		w.srv.Handle(context.Background(), [16]byte{sid}, c.st)
	}()
	return c
}

func (c *call) send(typ uint64, m proto.Message) {
	c.t.Helper()
	b, err := objects.Marshal(m)
	require.NoError(c.t, err)
	c.st.in <- frame.Frame{Type: typ, Payload: b}
}

func (c *call) read(typ uint64, m proto.Message) {
	c.t.Helper()
	select {
	case f := <-c.st.out:
		require.Equal(c.t, typ, f.Type)
		require.NoError(c.t, proto.Unmarshal(f.Payload, m))
	case code := <-c.st.reset:
		c.t.Fatalf("reset %d", code)
	case <-time.After(10 * time.Second):
		c.t.Fatal("no answer")
	}
}

func (c *call) wasReset() {
	c.t.Helper()
	select {
	case <-c.st.reset:
	case f := <-c.st.out:
		c.t.Fatalf("answered with frame %#x", f.Type)
	case <-time.After(10 * time.Second):
		c.t.Fatal("not reset")
	}
}

func (c *call) hello(purpose uint32) *pb.Puzzle {
	c.send(TypeHello, &pb.Hello{Req: 5, Purpose: purpose})
	p := &pb.Puzzle{}
	c.read(TypePuzzle, p)
	require.Equal(c.t, uint64(5), p.GetReq())
	require.NotEmpty(c.t, p.GetChallenge())
	return p
}

func TestARequestIsAnsweredAfterItsPuzzle(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.MaxBits = 8 })
	b := w.body("alice")
	b.Findable = true
	raw := w.seal("alice", b)

	c := w.open(t, 1)
	p := c.hello(PurposeClaim)
	assert.Equal(t, uint32(8), p.GetBits())
	c.send(TypeClaim, &pb.Claim{Req: 6, Claim: raw, Solution: Solve(p.GetChallenge(), raw, p.GetBits())})
	res := &pb.Result{}
	c.read(TypeResult, res)
	require.Equal(t, StatusOK, res.GetStatus())
	assert.NotEmpty(t, res.GetRecord())
	assert.Equal(t, uint64(6), res.GetReq())

	c = w.open(t, 2)
	p = c.hello(PurposeLookup)
	c.send(TypeLookup, &pb.Lookup{Req: 6, Name: "alice", Solution: Solve(p.GetChallenge(), []byte("alice"), p.GetBits())})
	rec := &pb.Record{}
	c.read(TypeRecord, rec)
	assert.NotEmpty(t, rec.GetRecord())

	c = w.open(t, 3)
	p = c.hello(PurposeSearch)
	c.send(TypeSearch, &pb.Search{Req: 6, Prefix: "ali", Solution: Solve(p.GetChallenge(), []byte("ali"), p.GetBits())})
	found := &pb.Found{}
	c.read(TypeFound, found)
	assert.Equal(t, []string{"alice"}, found.GetNames())
}

func TestAWrongSolutionIsNotServed(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.MaxBits = 20 })
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status)

	c := w.open(t, 1)
	c.hello(PurposeLookup)
	c.send(TypeLookup, &pb.Lookup{Req: 6, Name: "alice", Solution: []byte{1}})
	rec := &pb.Record{}
	c.read(TypeRecord, rec)
	assert.Equal(t, StatusPuzzle, rec.GetStatus())
	assert.Empty(t, rec.GetRecord())

	c = w.open(t, 2)
	c.hello(PurposeClaim)
	c.send(TypeClaim, &pb.Claim{Req: 6, Claim: w.seal("bob", w.body("bobby")), Solution: []byte{1}})
	res := &pb.Result{}
	c.read(TypeResult, res)
	assert.Equal(t, StatusPuzzle, res.GetStatus())
	assert.Equal(t, StatusOK, w.claim("carol", "bobby").Status, "nothing was taken")
}

func TestASessionCarriesOneRequest(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.MaxBits = 4 })
	c := w.open(t, 1)
	c.hello(PurposeSearch)
	w.open(t, 1).wasReset()
	close(c.st.in)
	<-c.done
	w.open(t, 1).wasReset()
	w.open(t, 2).hello(PurposeSearch)
}

func TestARequestOfAnotherPurposeIsRefused(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.MaxBits = 4 })
	c := w.open(t, 1)
	p := c.hello(PurposeSearch)
	c.send(TypeLookup, &pb.Lookup{Req: 6, Name: "alice", Solution: Solve(p.GetChallenge(), []byte("alice"), 4)})
	c.wasReset()

	c = w.open(t, 2)
	c.send(TypeHello, &pb.Hello{Req: 1, Purpose: 9})
	c.wasReset()
}
