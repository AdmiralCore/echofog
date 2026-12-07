package servernode_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/names"
	namespb "github.com/echofog/echofog-core/internal/v2/names/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/servernode"
	"github.com/echofog/echofog-core/internal/v2/service"
)

func namesConfig(t *testing.T) servernode.Config {
	cfg := servernode.DefaultConfig()
	cfg.Roles = []string{"names"}
	cfg.Listen = []servernode.ListenSpec{{Suite: "noise3", Bind: fmt.Sprintf("127.0.0.1:%d", freeUDPPort(t)), Advertise: "127.0.0.1"}}
	return cfg
}

// namesKeyOf reads the key of the line the operator puts into the signed list.
func namesKeyOf(t *testing.T, line string, device [32]byte) keys.AKey {
	t.Helper()
	fields := strings.Fields(line)
	if len(fields) != 5 || fields[0] != "#names" || fields[1] != "v=1" || fields[4] != "role=primary" {
		t.Fatalf("names line %q", line)
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(fields[2], "key="))
	var key keys.AKey
	if err == nil {
		key, err = keys.ParseKind(b, keys.Ed25519)
	}
	if err != nil {
		t.Fatalf("names line %q: %v", line, err)
	}
	if got := strings.TrimPrefix(fields[3], "device="); got != base64.RawURLEncoding.EncodeToString(device[:]) {
		t.Fatalf("names line %q: device %q", line, got)
	}
	return key
}

func TestANameServerTakesAClaimOverASession(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	if _, err := servernode.Init(dir, namesConfig(t)); err != nil {
		t.Fatal(err)
	}
	srv, _ := startServer(t, dir)
	raw, err := srv.PeerCard(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	card, err := objects.VerifyCard(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(card.Services(), func(o *objpb.ServiceOffer) bool {
		return o.GetId() == uint32(service.Names) && slices.Equal(o.GetVersions(), []uint32{1})
	}) {
		t.Fatalf("the card does not offer names/1: %v", card.Services())
	}
	key := namesKeyOf(t, srv.NamesLine(), card.DeviceID)

	client := newClient(t)
	client.Register(names.Spec(), func(_ context.Context, _ node.Peer, st *mux.Stream) { st.Reset(frame.CodeServiceUnsupported) })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, st, err := client.Open(ctx, node.DeviceID(card.DeviceID), service.Names, node.DialOpt{Card: card})
	if err != nil {
		t.Fatalf("open names/1: %v", err)
	}
	st.SetLimiter(names.Spec().Versions[names.Version].Limiter())
	ask := func(typ uint64, m proto.Message, wantType uint64, answer proto.Message) {
		t.Helper()
		b, err := objects.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.WriteFrame(typ, 0, b); err != nil {
			t.Fatal(err)
		}
		_ = st.SetReadDeadline(time.Now().Add(20 * time.Second))
		f, err := st.ReadFrame()
		if err != nil {
			t.Fatal(err)
		}
		if f.Type != wantType {
			t.Fatalf("frame %#x, want %#x", f.Type, wantType)
		}
		if err := proto.Unmarshal(f.Payload, answer); err != nil {
			t.Fatal(err)
		}
	}
	puzzle := &namespb.Puzzle{}
	ask(names.TypeHello, &namespb.Hello{Req: 1, Purpose: names.PurposeClaim}, names.TypePuzzle, puzzle)

	account, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	defer account.Destroy()
	var claim []byte
	if err := account.Account.WithSigner(func(s *keys.Signer) error {
		claim, err = names.SealClaim(s, &objpb.NameClaim{Kind: names.KindOfficial, Name: "alice", Issued: uint64(time.Now().Unix()), Server: card.DeviceID[:]})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res := &namespb.Result{}
	ask(names.TypeClaim, &namespb.Claim{Req: 2, Claim: claim, Solution: names.Solve(puzzle.GetChallenge(), claim, puzzle.GetBits())}, names.TypeResult, res)
	if res.GetStatus() != names.StatusOK {
		t.Fatalf("status %d", res.GetStatus())
	}
	if _, err := names.OpenRecord(res.GetRecord(), []keys.AKey{key}, time.Now()); err != nil {
		t.Fatalf("the record does not verify under the key of the list line: %v", err)
	}
}

func TestTheNamesKeyIsMadeOnceAndKeptPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	if _, err := servernode.Init(dir, namesConfig(t)); err != nil {
		t.Fatal(err)
	}
	first, _ := startServer(t, dir)
	line := first.NamesLine()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(filepath.Join(dir, "names-line.txt"))
	if err != nil || strings.TrimSpace(string(written)) != line || line == "" {
		t.Fatalf("names-line.txt %q, %v; want %q", written, err, line)
	}
	fi, err := os.Stat(filepath.Join(dir, "names-key.json"))
	if err != nil {
		t.Fatal(err)
	}
	if os.PathSeparator == '/' && fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("names-key.json has mode %v", fi.Mode())
	}
	again, _ := startServer(t, dir)
	if got := again.NamesLine(); got != line {
		t.Fatalf("a second start has another key: %q, was %q", got, line)
	}
}

// A client reaches the name server through a relay by its node ID, which a hidden node refuses.
func TestAHiddenNodeIsNoNameServer(t *testing.T) {
	cfg := namesConfig(t)
	cfg.Visibility = "hidden"
	if err := cfg.Validate(); err == nil {
		t.Fatal("a hidden name server was accepted")
	}
	cfg.Visibility = ""
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}
