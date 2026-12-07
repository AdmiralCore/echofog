package names

import (
	"context"
	"log/slog"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/store"
)

func Valid(string) bool              { return false }
func Skeleton(string) string         { return "" }
func Reserved(string, []string) bool { return false }

type Claim struct {
	Env     *objects.Envelope
	Account keys.AKey
	Body    *objpb.NameClaim
}

type Record struct {
	Claim          *Claim
	Since, Checked uint64
}

func SealClaim(account *keys.Signer, body *objpb.NameClaim) ([]byte, error) {
	b, err := objects.Marshal(body)
	if err != nil {
		return nil, err
	}
	return objects.Seal(objects.LabelNameClaim, account, 1, 1, b)
}

func OpenClaim([]byte) (*Claim, error)                                   { return &Claim{Env: &objects.Envelope{}}, nil }
func SealRecord(*keys.Signer, []byte, uint64, time.Time) ([]byte, error) { return nil, nil }

func OpenRecord([]byte, []keys.AKey, time.Time) (*Record, error) {
	return &Record{Claim: &Claim{Body: &objpb.NameClaim{}}}, nil
}

func Solve([]byte, []byte, uint32) []byte        { return nil }
func Solved([]byte, []byte, []byte, uint32) bool { return false }
func registrationBits(int) uint32                { return 0 }

type Config struct {
	KV         store.KV
	Key        *keys.Signer
	Device     [32]byte
	Now        func() time.Time
	IsRelay    func([32]byte) bool
	EntryLine  func(string) bool
	Reserved   []string
	QueueAfter int
	QueueCap   int
	PerSecond  int
	MaxBits    uint32
	Log        *slog.Logger
}

type Server struct{}

type Answer struct {
	Status  uint32
	RetryAt uint64
	Record  []byte
}

type Found struct {
	Names   []string
	More    bool
	Status  uint32
	RetryAt uint64
}

type Stream interface {
	ReadFrame() (frame.Frame, error)
	WriteFrame(typ uint64, flags byte, payload []byte) error
	SetReadDeadline(time.Time) error
	CloseWrite() error
	Reset(code uint64)
}

func New(Config) (*Server, error)                                 { return &Server{}, nil }
func (s *Server) ClaimBits() uint32                               { return 0 }
func (s *Server) BitsFor([]byte) uint32                           { return 0 }
func (s *Server) Claim([]byte) Answer                             { return Answer{Status: 99} }
func (s *Server) Lookup(string) Answer                            { return Answer{Status: 99} }
func (s *Server) Search(string) Found                             { return Found{Status: 99} }
func (s *Server) Remove(string) error                             { return nil }
func (s *Server) Handle(_ context.Context, _ [16]byte, st Stream) { st.Reset(0) }
