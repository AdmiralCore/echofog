package names

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/keys"
	pb "github.com/echofog/echofog-core/internal/v2/names/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/store"
)

var (
	// ErrNoNames: the signed list names no name server, there are no names features.
	ErrNoNames = errors.New("names: no name server in the list")
	// ErrUnavailable: no usable answer. It says nothing about the name.
	ErrUnavailable = errors.New("names: the server did not answer")
	// ErrNotFound: there is no record to use for the name.
	ErrNotFound = errors.New("names: not found")
	// ErrServerUnknown: the signed list has no card of the name server's device, so it cannot be dialed.
	ErrServerUnknown = errors.New("names-server-unknown")
	// ErrNoRelay: no relay can carry the request, which never goes directly (names.md §6).
	ErrNoRelay = errors.New("names: no relay to the server")
	// ErrTooHard: the puzzle is above what a client takes on (names.md §7).
	ErrTooHard = errors.New("names: the puzzle is too hard")
)

// ServerLine is one `#names` line of the signed list.
type ServerLine struct {
	Key keys.AKey
	// Node is where the card of the server is looked for, Device what that card has to be of.
	Node, Device [32]byte
	Primary      bool
}

// Net opens a names/1 stream to a name server: a session of its own, under a throwaway identity,
// through a relay and never directly (names.md §6). close ends the session.
type Net interface {
	Open(ctx context.Context, server ServerLine) (st Stream, close func(), err error)
}

// ClientConfig is what the node gives the client.
type ClientConfig struct {
	Net     Net
	KV      store.KV
	Now     func() time.Time
	Servers func() []ServerLine
	IsRelay func([32]byte) bool
}

// Client is the names/1 client.
type Client struct {
	cfg ClientConfig
	mu  sync.Mutex // the numbers that only rise
}

// Wish is what the account wants its name to be.
type Wish struct {
	Name              string
	Findable, Release bool
	Reach             string
}

// Person is who an accepted record names.
type Person struct {
	Name    string
	Account keys.AKey
	Reach   string
	Server  keys.AKey
	Checked time.Time
	Issued  uint64
}

// Mark is what is kept beside a contact added by name.
type Mark struct {
	Name      string
	Account   keys.AKey
	Server    keys.AKey
	Checked   time.Time
	Confirmed bool
	// Moved: a check found the name leading to another account.
	Moved bool
	// Due is when the weekly check of this name comes.
	Due time.Time
}

// Shown is what the contact card says: the date of the record that last named the same account,
// zero when there is no mark, and whether the name now leads to another key.
func (m Mark) Shown() (checked time.Time, moved bool) {
	if m.Confirmed {
		checked = m.Checked
	}
	return checked, m.Moved
}

// CheckResult is what a check of a contact's name found.
type CheckResult int

const (
	CheckSkipped CheckResult = iota
	CheckSame
	CheckMoved
	CheckGone
)

// NewClient makes a client over what the node gives it.
func NewClient(cfg ClientConfig) *Client { return &Client{cfg: cfg} }

const (
	maxServers    = 4
	maxBitsTaken  = 26
	requestTerm   = 10 * time.Second
	renewAfter    = 30 * 24 * time.Hour
	reachMargin   = 3 * 24 * time.Hour
	searchResults = 20
)

// ParseList reads the `#names` lines of a signed list that was verified. A line this build does not
// understand is skipped; at most four count.
func ParseList(text string) []ServerLine {
	var out []ServerLine
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) != 6 || f[0] != "#names" || f[1] != "v=1" {
			continue
		}
		key, okKey := strings.CutPrefix(f[2], "key=")
		device, okDevice := strings.CutPrefix(f[3], "device=")
		node, okNode := strings.CutPrefix(f[4], "node=")
		role, okRole := strings.CutPrefix(f[5], "role=")
		if !okKey || !okNode || !okDevice || !okRole || role != "primary" && role != "copy" {
			continue
		}
		k, err := base64.RawURLEncoding.DecodeString(key)
		if err != nil {
			continue
		}
		akey, err := keys.ParseKind(k, keys.Ed25519)
		if err != nil {
			continue
		}
		n, err := base64.RawURLEncoding.DecodeString(node)
		if err != nil || len(n) != 32 {
			continue
		}
		d, err := base64.RawURLEncoding.DecodeString(device)
		if err != nil || len(d) != 32 {
			continue
		}
		out = append(out, ServerLine{Key: akey, Node: [32]byte(n), Device: [32]byte(d), Primary: role == "primary"})
		if len(out) == maxServers {
			break
		}
	}
	return out
}

// servers are the lines in force, the primary first.
func (c *Client) servers() (all []ServerLine, primary ServerLine, err error) {
	all = slices.Clone(c.cfg.Servers())
	slices.SortStableFunc(all, func(a, b ServerLine) int {
		switch {
		case a.Primary == b.Primary:
			return 0
		case a.Primary:
			return -1
		}
		return 1
	})
	if len(all) == 0 || !all[0].Primary {
		return nil, ServerLine{}, ErrNoNames
	}
	return all, all[0], nil
}

// ask is one request in a session of its own: HELLO, the puzzle, the request and its answer.
func (c *Client) ask(ctx context.Context, server ServerLine, purpose uint32, work []byte, typ uint64,
	request func(solution []byte) proto.Message, want uint64, answer proto.Message) error {
	ctx, cancel := context.WithTimeout(ctx, 3*requestTerm)
	defer cancel()
	st, done, err := c.cfg.Net.Open(ctx, server)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer done()
	read := func(wantType uint64, m proto.Message) error {
		_ = st.SetReadDeadline(time.Now().Add(requestTerm))
		f, err := st.ReadFrame()
		if err != nil || f.Type != wantType || !decode(f.Payload, m) {
			return ErrUnavailable
		}
		return nil
	}
	write := func(t uint64, m proto.Message) error {
		b, err := objects.Marshal(m)
		if err != nil {
			return err
		}
		if st.WriteFrame(t, 0, b) != nil {
			return ErrUnavailable
		}
		return nil
	}
	if err := write(TypeHello, &pb.Hello{Req: 1, Purpose: purpose}); err != nil {
		return err
	}
	puzzle := &pb.Puzzle{}
	if err := read(TypePuzzle, puzzle); err != nil {
		return err
	}
	if puzzle.GetBits() > maxBitsTaken {
		return fmt.Errorf("%w: %w", ErrUnavailable, ErrTooHard)
	}
	solution := Solve(puzzle.GetChallenge(), work, puzzle.GetBits())
	if ctx.Err() != nil {
		return ErrUnavailable
	}
	if err := write(typ, request(solution)); err != nil {
		return err
	}
	return read(want, answer)
}

// pending is the claim the server has not given its last word about.
type pending struct {
	Name              string
	Findable, Release bool
	At                int64
	Claim             []byte
}

var pendingKey = []byte("pending")

// pendingLife is as long as the server keeps a claim waiting (names.md §7).
const pendingLife = 24 * time.Hour

// Send gives the wish to the primary server. The answer's status is the server's word; the error is
// that there was none. While the server has not said its last word (queued, busy, no answer) the
// same wish is sent as the same bytes, so that a place in the queue is kept (names.md §7).
func (c *Client) Send(ctx context.Context, account *keys.Signer, w Wish) (Answer, error) {
	_, primary, err := c.servers()
	if err != nil {
		return Answer{}, err
	}
	w.Name, w.Findable = strings.ToLower(w.Name), w.Findable && !w.Release
	raw, again := c.waiting(account, primary, w)
	for {
		if raw == nil {
			if raw, err = c.sign(account, primary, w); err != nil {
				return Answer{}, err
			}
		}
		res := &pb.Result{}
		if err := c.ask(ctx, primary, PurposeClaim, raw, TypeClaim, func(s []byte) proto.Message {
			return &pb.Claim{Req: 2, Claim: raw, Solution: s}
		}, TypeResult, res); err != nil {
			return Answer{}, err
		}
		switch res.GetStatus() {
		case StatusQueued, StatusRate, StatusPuzzle:
		case StatusStale:
			if err := c.cfg.KV.Delete(pendingKey); err != nil {
				return Answer{}, err
			}
			if again { // it never arrived or its wait ran out: signed anew, once
				raw, again = nil, false
				continue
			}
		default:
			if err := c.cfg.KV.Delete(pendingKey); err != nil {
				return Answer{}, err
			}
		}
		return Answer{Status: res.GetStatus(), RetryAt: res.GetRetryAt(), Record: res.GetRecord()}, nil
	}
}

// waiting is the claim already made for this wish by this account for this server.
func (c *Client) waiting(account *keys.Signer, primary ServerLine, w Wish) ([]byte, bool) {
	b, err := c.cfg.KV.Get(pendingKey)
	var p pending
	if err != nil || json.Unmarshal(b, &p) != nil || p.Name != w.Name || p.Findable != w.Findable || p.Release != w.Release ||
		c.cfg.Now().Sub(time.Unix(p.At, 0)) > pendingLife {
		return nil, false
	}
	claim, err := OpenClaim(p.Claim)
	// a link replaced since must not be published again, even at the price of the place in the queue
	if err != nil || !claim.Account.Equal(account.Public()) || !bytes.Equal(claim.Body.GetServer(), primary.Device[:]) ||
		w.Findable && claim.Body.GetReach() != w.Reach {
		return nil, false
	}
	return p.Claim, true
}

// sign makes the claim of a wish and keeps it before it leaves.
func (c *Client) sign(account *keys.Signer, primary ServerLine, w Wish) ([]byte, error) {
	body := &objpb.NameClaim{Kind: KindOfficial, Name: w.Name, Release: w.Release, Findable: w.Findable, Server: primary.Device[:]}
	// with the switch off nothing that leads to the user leaves the node
	if body.Findable {
		body.Reach = w.Reach
	}
	var err error
	if body.Issued, err = c.nextIssued(); err != nil {
		return nil, err
	}
	raw, err := SealClaim(account, body)
	if err != nil {
		return nil, err
	}
	p, err := json.Marshal(pending{Name: w.Name, Findable: w.Findable, Release: w.Release, At: c.cfg.Now().Unix(), Claim: raw})
	if err != nil {
		return nil, err
	}
	return raw, c.cfg.KV.Put(pendingKey, p)
}

// nextIssued rises with every claim, also when the clock did not move or went back.
func (c *Client) nextIssued() (uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	last, err := c.number([]byte("issued"))
	if err != nil {
		return 0, err
	}
	next := max(uint64(c.cfg.Now().Unix()), last+1)
	return next, c.cfg.KV.Put([]byte("issued"), binary.BigEndian.AppendUint64(nil, next))
}

func (c *Client) number(key []byte) (uint64, error) {
	v, err := c.cfg.KV.Get(key)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return 0, nil
	case err != nil:
		return 0, err
	case len(v) != 8:
		return 0, nil
	}
	return binary.BigEndian.Uint64(v), nil
}

// seenKey does not hold the name in the clear beside the number: the store is sealed anyway, the key is not.
func seenKey(name string) []byte {
	h := sha256.Sum256([]byte(name))
	return append([]byte("seen:"), h[:]...)
}

// remember keeps the highest issued of the claims accepted for a name.
func (c *Client) remember(name string, issued uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	last, err := c.number(seenKey(name))
	if err != nil || issued <= last {
		return err
	}
	return c.cfg.KV.Put(seenKey(name), binary.BigEndian.AppendUint64(nil, issued))
}

func clean(name string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
}

// Lookup asks for the record of an exact name and checks it (names.md §8). A copy is asked when the
// primary does not answer.
func (c *Client) Lookup(ctx context.Context, name string) (Person, error) {
	all, primary, err := c.servers()
	if err != nil {
		return Person{}, err
	}
	name = clean(name)
	if !Valid(name) {
		return Person{}, ErrNotFound
	}
	for _, s := range all {
		res := &pb.Record{}
		err = c.ask(ctx, s, PurposeLookup, []byte(name), TypeLookup, func(sol []byte) proto.Message {
			return &pb.Lookup{Req: 2, Name: name, Solution: sol}
		}, TypeRecord, res)
		if err != nil {
			continue
		}
		if res.GetStatus() != StatusOK {
			return Person{}, ErrUnavailable
		}
		if len(res.GetRecord()) == 0 {
			return Person{}, ErrNotFound
		}
		return c.accept(name, res.GetRecord(), all, primary)
	}
	return Person{}, err
}

func (c *Client) accept(name string, raw []byte, all []ServerLine, primary ServerLine) (Person, error) {
	trusted := make([]keys.AKey, len(all))
	for i, s := range all {
		trusted[i] = s.Key
	}
	now := c.cfg.Now()
	rec, err := OpenRecord(raw, trusted, now)
	if err != nil {
		return Person{}, ErrNotFound
	}
	body := rec.Claim.Body
	if body.GetKind() != KindOfficial || body.GetName() != name || !bytes.Equal(body.GetServer(), primary.Device[:]) ||
		!body.GetFindable() || body.GetRelease() || !now.Before(time.Unix(int64(body.GetIssued()), 0).Add(Term)) {
		return Person{}, ErrNotFound
	}
	if reach := body.GetReach(); reach != "" {
		// the checks of the server, except that a node named by n= is not refused: it waits for consent
		check := &Server{cfg: Config{IsRelay: c.cfg.IsRelay, EntryLine: func(string) bool { return true }}}
		if !check.reachOK(reach, rec.Claim.Account, now) {
			return Person{}, ErrNotFound
		}
	}
	last, err := c.number(seenKey(name))
	if err != nil || body.GetIssued() < last {
		return Person{}, ErrUnavailable
	}
	if err := c.remember(name, body.GetIssued()); err != nil {
		return Person{}, ErrUnavailable
	}
	var server keys.AKey
	for _, k := range trusted {
		if e, err := objects.Parse(raw); err == nil && k.Equal(e.Signer) {
			server = k
		}
	}
	return Person{Name: name, Account: rec.Claim.Account, Reach: body.GetReach(), Server: server,
		Checked: time.Unix(int64(rec.Checked), 0), Issued: body.GetIssued()}, nil
}

// Search answers the findable names that start with prefix.
func (c *Client) Search(ctx context.Context, prefix string) ([]string, bool, error) {
	all, _, err := c.servers()
	if err != nil {
		return nil, false, err
	}
	prefix = clean(prefix)
	if len(prefix) < minName || len(prefix) > maxName || !nameChars(prefix) {
		return nil, false, ErrNotFound
	}
	for _, s := range all {
		res := &pb.Found{}
		err = c.ask(ctx, s, PurposeSearch, []byte(prefix), TypeSearch, func(sol []byte) proto.Message {
			return &pb.Search{Req: 2, Prefix: prefix, Solution: sol}
		}, TypeFound, res)
		if err != nil {
			continue
		}
		if res.GetStatus() != StatusOK {
			return nil, false, ErrUnavailable
		}
		var out []string
		for _, n := range res.GetNames() {
			if Valid(n) && strings.HasPrefix(n, prefix) && len(out) < searchResults {
				out = append(out, n)
			}
		}
		return out, res.GetMore(), nil
	}
	return nil, false, err
}

func markKey(node [32]byte) []byte { return append([]byte("mark:"), node[:]...) }

// Pin keeps the name beside a contact added from a record. The contact is its account key.
func (c *Client) Pin(node [32]byte, f Person) error {
	if err := c.cfg.KV.Put(pinnedKey(f.Name), node[:]); err != nil {
		return fmt.Errorf("names: pin the name: %w", err)
	}
	return c.putMark(node, Mark{Name: f.Name, Account: f.Account, Server: f.Server, Checked: f.Checked, Confirmed: true,
		Due: c.cfg.Now().Add(time.Hour + rand.N(checkEvery))})
}

func (c *Client) putMark(node [32]byte, m Mark) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return c.cfg.KV.Put(markKey(node), b)
}

func pinnedKey(name string) []byte { return []byte("pinned:" + name) }

// PinnedAs is the contact last added under that name.
func (c *Client) PinnedAs(name string) ([32]byte, Mark, bool) {
	var node [32]byte
	b, err := c.cfg.KV.Get(pinnedKey(clean(name)))
	if err != nil || len(b) != len(node) {
		return node, Mark{}, false
	}
	copy(node[:], b)
	m, ok := c.Mark(node)
	return node, m, ok
}

const (
	// checkEvery is how often a contact's name is looked up again when the user turned that on
	// (names.md §8).
	checkEvery = 7 * 24 * time.Hour
	// checkJitter moves each next check, so that contacts do not stay in step.
	checkJitter = 24 * time.Hour
	// A check later than overdueAfter (the app was off, or the switch was) is not made at once with
	// all the others: it gets a time of its own within overdueSpread.
	overdueAfter  = time.Hour
	overdueSpread = 2 * time.Hour
)

// CheckDue says that the weekly check of that contact's name is due. A check long overdue is
// given a new random time instead.
func (c *Client) CheckDue(node [32]byte) bool {
	m, ok := c.Mark(node)
	now := c.cfg.Now()
	if !ok || now.Before(m.Due) {
		return false
	}
	if now.Sub(m.Due) <= overdueAfter+overdueSpread && !m.Due.IsZero() {
		return true
	}
	m.Due = now.Add(time.Minute + rand.N(overdueSpread-time.Minute))
	// not kept: it stays overdue and is looked at again
	_ = c.putMark(node, m)
	return false
}

// Mark is what is kept about the name of a contact.
func (c *Client) Mark(node [32]byte) (Mark, bool) {
	b, err := c.cfg.KV.Get(markKey(node))
	var m Mark
	if err != nil || json.Unmarshal(b, &m) != nil {
		return Mark{}, false
	}
	return m, true
}

// Check looks the name of a contact up again. It never replaces the key: a name that moved loses its
// mark; a check that could not be made changes nothing.
func (c *Client) Check(ctx context.Context, node [32]byte) (CheckResult, error) {
	m, ok := c.Mark(node)
	if !ok {
		return CheckSkipped, ErrNotFound
	}
	found, err := c.Lookup(ctx, m.Name)
	res := CheckSame
	switch {
	case errors.Is(err, ErrNotFound):
		res, m.Confirmed = CheckGone, false
	case err != nil:
		return CheckSkipped, err
	case !found.Account.Equal(m.Account):
		res, m.Confirmed, m.Moved = CheckMoved, false, true
	default:
		m.Confirmed, m.Moved, m.Server, m.Checked = true, false, found.Server, found.Checked
	}
	m.Due = c.cfg.Now().Add(checkEvery - checkJitter + rand.N(2*checkJitter))
	return res, c.putMark(node, m)
}

// Weekly is the switch "check contacts' names weekly", off until the user turns it on.
func (c *Client) Weekly() bool {
	v, err := c.cfg.KV.Get([]byte("weekly"))
	return err == nil && len(v) == 1 && v[0] == 1
}

// SetWeekly sets that switch.
func (c *Client) SetWeekly(on bool) error {
	v := byte(0)
	if on {
		v = 1
	}
	return c.cfg.KV.Put([]byte("weekly"), []byte{v})
}

// RenewalDue says that a fresh claim is to be sent: the newest one is older than 30 days, or the
// invitation in it ends soon (reachEnds is zero when there is none).
func RenewalDue(issued, reachEnds, now time.Time) bool {
	return now.Sub(issued) > renewAfter || !reachEnds.IsZero() && reachEnds.Sub(now) < reachMargin
}
