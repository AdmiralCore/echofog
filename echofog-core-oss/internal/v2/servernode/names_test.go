package servernode_test

import (
	"bytes"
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

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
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
func namesKeyOf(t *testing.T, line string, device, nodeID [32]byte) keys.AKey {
	t.Helper()
	fields := strings.Fields(line)
	if len(fields) != 6 || fields[0] != "#names" || fields[1] != "v=1" || fields[5] != "role=primary" {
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
	if got := strings.TrimPrefix(fields[4], "node="); got != base64.RawURLEncoding.EncodeToString(nodeID[:]) {
		t.Fatalf("names line %q: node %q", line, got)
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
	key := namesKeyOf(t, srv.NamesLine(), card.DeviceID, card.NodeID)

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

// entryOf runs `v2 entry` on a profile and returns the lines it prints for the signed list.
func entryOf(t *testing.T, dir string) []string {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := servernode.Main([]string{"entry", "--data", dir}, nil, &out, &errOut); code != 0 {
		t.Fatalf("entry: %d %s", code, errOut.String())
	}
	return strings.FieldsFunc(out.String(), func(r rune) bool { return r == 10 || r == 13 })
}

func TestEntryPrintsTheNamesLineOfTheList(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	if _, err := servernode.Init(dir, namesConfig(t)); err != nil {
		t.Fatal(err)
	}
	srv, _ := startServer(t, dir)
	var found bool
	for _, l := range entryOf(t, dir) {
		found = found || l == srv.NamesLine()
	}
	if !found || srv.NamesLine() == "" {
		t.Fatalf("`v2 entry` does not print %q", srv.NamesLine())
	}
	// The lines go into a signed list, and one expired line makes the whole list unusable: nothing
	// printed may carry a term.
	text := strings.Join(entryOf(t, dir), "\n")
	entries, err := bootstrap.Parse(text, time.Now().AddDate(20, 0, 0))
	if err != nil || len(entries) == 0 {
		t.Fatalf("the lines do not last: %d entries, %v", len(entries), err)
	}
	for _, e := range entries {
		if e.Kind != bootstrap.KindDevice {
			t.Fatalf("not an address line: %q", e.Line)
		}
	}
}

// A client asks through a relay only (names.md §6): the name server joins the relay by its
// bootstrap lines and is dialled by a client that holds a session with the same relay.
func TestANameServerIsReachedThroughARelay(t *testing.T) {
	reachThroughRelay(t, false)
}

// The relay may be away: a name server that joined it only once at start would stay unreachable.
func TestANameServerJoinsARelayThatCameBack(t *testing.T) {
	defer servernode.SetNamesRejoin(time.Second)()
	reachThroughRelay(t, true)
}

func reachThroughRelay(t *testing.T, relayLate bool) {
	t.Helper()
	// a relay with a cover, as an official one: its entry lines are enough to join it
	relayDir, _ := coverProfile(t)
	relay, _ := startServer(t, relayDir)
	cfg := namesConfig(t)
	for _, l := range entryOf(t, relayDir) {
		cfg.Bootstrap = append(cfg.Bootstrap, l)
	}
	if relayLate {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := relay.Close(ctx); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(t.TempDir(), "names")
	if _, err := servernode.Init(dir, cfg); err != nil {
		t.Fatal(err)
	}
	srv, _ := startServer(t, dir)
	if relayLate {
		time.Sleep(3 * time.Second) // the join of the start has failed by now
		relay, _ = startServer(t, relayDir)
	}
	cardOf := func(s *servernode.Server) *objects.Card {
		raw, err := s.PeerCard(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		c, err := objects.VerifyCard(raw, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	rc, nc := cardOf(relay), cardOf(srv)

	client := newClient(t)
	client.Register(names.Spec(), func(_ context.Context, _ node.Peer, st *mux.Stream) { st.Reset(frame.CodeServiceUnsupported) })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, _, err := client.Session(ctx, node.DeviceID(rc.DeviceID), node.DialOpt{Card: rc}); err != nil {
		t.Fatalf("session with the relay: %v", err)
	}
	for {
		_, st, err := client.Open(ctx, node.DeviceID(nc.DeviceID), service.Names, node.DialOpt{Card: nc, ViaRelay: true})
		if err == nil {
			st.SetLimiter(names.Spec().Versions[names.Version].Limiter())
			b, err := objects.Marshal(&namespb.Hello{Req: 1, Purpose: names.PurposeLookup})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.WriteFrame(names.TypeHello, 0, b); err != nil {
				t.Fatal(err)
			}
			_ = st.SetReadDeadline(time.Now().Add(20 * time.Second))
			f, err := st.ReadFrame()
			if err != nil || f.Type != names.TypePuzzle {
				t.Fatalf("no puzzle through the relay: %#x %v", f.Type, err)
			}
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("the name server was not reached through the relay: %v", err)
		case <-time.After(time.Second):
		}
	}
}

// claimOver sends a claim of a new account for name in a session of its own and returns the status.
func claimOver(t *testing.T, card *objects.Card, name string) uint32 {
	t.Helper()
	client := newClient(t)
	client.Register(names.Spec(), func(_ context.Context, _ node.Peer, st *mux.Stream) { st.Reset(frame.CodeServiceUnsupported) })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, st, err := client.Open(ctx, node.DeviceID(card.DeviceID), service.Names, node.DialOpt{Card: card})
	if err != nil {
		t.Fatalf("open names/1: %v", err)
	}
	st.SetLimiter(names.Spec().Versions[names.Version].Limiter())
	ask := func(typ uint64, m, answer proto.Message) {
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
		if err := proto.Unmarshal(f.Payload, answer); err != nil {
			t.Fatal(err)
		}
	}
	puzzle := &namespb.Puzzle{}
	ask(names.TypeHello, &namespb.Hello{Req: 1, Purpose: names.PurposeClaim}, puzzle)
	account, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	defer account.Destroy()
	var claim []byte
	if err := account.Account.WithSigner(func(s *keys.Signer) error {
		claim, err = names.SealClaim(s, &objpb.NameClaim{Kind: names.KindOfficial, Name: name, Issued: uint64(time.Now().Unix()), Server: card.DeviceID[:]})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res := &namespb.Result{}
	ask(names.TypeClaim, &namespb.Claim{Req: 2, Claim: claim, Solution: names.Solve(puzzle.GetChallenge(), claim, puzzle.GetBits())}, res)
	return res.GetStatus()
}

func TestTheOperatorRemovesAndReservesNames(t *testing.T) {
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
	command := func(wantCode int, sub, name string) {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := servernode.Main([]string{"names", sub, "--data", dir, name}, nil, &out, &errOut); code != wantCode {
			t.Fatalf("names %s %s: exit %d, want %d: %s%s", sub, name, code, wantCode, out.String(), errOut.String())
		}
	}
	command(0, "reserve", "alice")
	if got := claimOver(t, card, "alice"); got != names.StatusReserved {
		t.Fatalf("a reserved name: status %d", got)
	}
	command(0, "unreserve", "alice")
	if got := claimOver(t, card, "alice"); got != names.StatusOK {
		t.Fatalf("after unreserve: status %d", got)
	}
	command(0, "remove", "alice")
	if got := claimOver(t, card, "alice"); got != names.StatusTaken {
		t.Fatalf("a removed name: status %d", got)
	}
	command(1, "remove", "alice")
	command(1, "unreserve", "alice")
}
