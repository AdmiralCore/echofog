package node

import (
	"context"
	"encoding/hex"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/names"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// User names (docs/protocol/v2/names.md) as the window and the phone bridge call them. Times are
// unix seconds, 0 for none.

// namesTick is how often the waiting wish, the renewal and the weekly checks are looked at; each
// acts only when it is due.
const namesTick = 15 * time.Minute

// NamesStateDTO is the user's own name.
type NamesStateDTO struct {
	Available  bool             `json:"available"`
	Name       string           `json:"name"`
	Findable   bool             `json:"findable"`
	Renewed    int64            `json:"renewed"`
	RenameFrom int64            `json:"renameFrom"`
	Pending    *NamesPendingDTO `json:"pending"`
	Weekly     bool             `json:"weekly"`
}

// NamesPendingDTO is a change that waits to be sent or confirmed.
type NamesPendingDTO struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	RetryAt int64  `json:"retryAt"`
}

// NamesAnswerDTO answers a claim, a change of "find me by name" or a release.
type NamesAnswerDTO struct {
	Status  string `json:"status"`
	RetryAt int64  `json:"retryAt"`
}

// NamesFoundDTO answers a search by the beginning of a name.
type NamesFoundDTO struct {
	Status  string   `json:"status"`
	Names   []string `json:"names"`
	More    bool     `json:"more"`
	RetryAt int64    `json:"retryAt"`
}

// NamesAddedDTO answers adding a contact by an exact name (app.NameAdded).
type NamesAddedDTO struct {
	Status        string `json:"status"`
	PeerID        string `json:"peerId"`
	MovedVerified bool   `json:"movedVerified"`
	RetryAt       int64  `json:"retryAt"`
}

// NamesContactDTO is the name of a contact; Name is empty for a contact that has none.
type NamesContactDTO struct {
	Status  string `json:"status"`
	Name    string `json:"name"`
	Checked int64  `json:"checked"`
	Moved   bool   `json:"moved"`
}

type v2Names struct {
	client    *names.Client
	keeper    *names.Keeper
	available func() bool
}

// startNames builds the names client of the session and keeps the name held. The first look is at
// once: a node that listens now but asked to be found while hidden stops being found.
func (s *v2Stack) startNames() {
	if s.rt == nil || s.account == nil || s.boot == nil {
		return
	}
	client := names.NewClient(names.ClientConfig{
		Net: s.rt.NamesNet(), KV: s.st.Store("v2/names"), Now: time.Now,
		Servers: s.boot.NameServers,
		IsRelay: func(node [32]byte) bool { return s.boot.RelayCard(node) != nil },
	})
	nm := &v2Names{
		client: client,
		keeper: names.NewKeeper(names.KeeperConfig{Client: client, Invites: s.rt.NameInvites(),
			Hidden: s.rt.ReachOnly, Account: s.account.WithSigner}),
		available: func() bool { return len(s.boot.NameServers()) > 0 },
	}
	s.names = nm
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(namesTick)
		defer t.Stop()
		for {
			s.tickNames(s.ctx, nm)
			select {
			case <-s.ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (s *v2Stack) tickNames(ctx context.Context, nm *v2Names) {
	if err := nm.keeper.Tick(ctx); err != nil && ctx.Err() == nil && s.log != nil {
		s.log.Warn("v2 names: the name was not kept up", "err", err)
	}
	if !nm.client.Weekly() || s.ap == nil {
		return
	}
	contacts, err := s.ap.Contacts()
	if err != nil {
		return
	}
	for _, c := range contacts {
		node, ok := nodeID(c.Node)
		if ok && !c.Blocked && ctx.Err() == nil && nm.client.CheckDue(node) {
			// a check that could not be made changes nothing and is due again at the next tick
			_, _ = nm.client.Check(ctx, node)
			return // one a tick: two asked together would be seen as of one person
		}
	}
}

func nodeID(text string) (id [32]byte, ok bool) {
	b, err := hex.DecodeString(text)
	if err != nil || len(b) != len(id) {
		return id, false
	}
	copy(id[:], b)
	return id, true
}

// v2NamesApp is the names client and the app layer of the running session.
func (n *NodeApi) v2NamesApp() (*v2Names, *app.App, error) {
	n.v2l.Lock()
	defer n.v2l.Unlock()
	if n.v2s == nil || n.v2s.names == nil {
		return nil, nil, ErrV2NotBuilt
	}
	return n.v2s.names, n.v2s.ap, nil
}

// unix is t in unix seconds, 0 for the zero time.
func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// NamesState is the user's own name; not available while no name server is listed.
func (n *NodeApi) NamesState() (NamesStateDTO, error) {
	nm, _, err := n.v2NamesApp()
	if err != nil {
		return NamesStateDTO{}, nil
	}
	st := nm.keeper.State()
	out := NamesStateDTO{Available: nm.available(), Name: st.Name, Findable: st.Findable,
		Renewed: unix(st.Renewed), RenameFrom: unix(st.RenameFrom), Weekly: nm.client.Weekly()}
	switch p := st.Pending; {
	case p != nil:
		out.Pending = &NamesPendingDTO{Name: p.Name, Status: p.Status, RetryAt: unix(p.RetryAt)}
	case st.Queued != nil:
		out.Pending = &NamesPendingDTO{Name: st.Queued.Name, Status: "queued"}
	}
	return out, nil
}

func (n *NodeApi) namesWish(do func(context.Context, *names.Keeper) (names.Outcome, error)) (NamesAnswerDTO, error) {
	nm, _, err := n.v2NamesApp()
	if err != nil {
		return NamesAnswerDTO{}, err
	}
	ctx, cancel := v2api.Ctx()
	defer cancel()
	out, err := do(ctx, nm.keeper)
	if err != nil {
		return NamesAnswerDTO{}, v2api.Err(err)
	}
	return NamesAnswerDTO{Status: out.Status, RetryAt: unix(out.RetryAt)}, nil
}

// NamesClaim takes the name, or changes to it.
func (n *NodeApi) NamesClaim(name string, findable bool) (NamesAnswerDTO, error) {
	return n.namesWish(func(ctx context.Context, k *names.Keeper) (names.Outcome, error) {
		return k.Claim(ctx, name, findable)
	})
}

// NamesSetFindable turns "find me by name" on or off.
func (n *NodeApi) NamesSetFindable(on bool) (NamesAnswerDTO, error) {
	return n.namesWish(func(ctx context.Context, k *names.Keeper) (names.Outcome, error) {
		return k.SetFindable(ctx, on)
	})
}

// NamesRelease gives the name up.
func (n *NodeApi) NamesRelease() (NamesAnswerDTO, error) {
	return n.namesWish(func(ctx context.Context, k *names.Keeper) (names.Outcome, error) {
		return k.Release(ctx)
	})
}

// NamesSearch lists the findable names that start with prefix.
func (n *NodeApi) NamesSearch(prefix string) (NamesFoundDTO, error) {
	nm, _, err := n.v2NamesApp()
	if err != nil {
		return NamesFoundDTO{}, err
	}
	ctx, cancel := v2api.Ctx()
	defer cancel()
	found, more, err := nm.client.Search(ctx, prefix)
	switch s := names.StatusOf(err); {
	case err == nil, s == "not-found":
		return NamesFoundDTO{Status: "ok", Names: found, More: more}, nil
	case s != "":
		return NamesFoundDTO{Status: s}, nil
	}
	return NamesFoundDTO{}, v2api.Err(err)
}

// NamesAdd adds the contact of an exact name. consent and newKey are the user's yes to the two
// questions the answers "entry-needs-consent" and "key-changed" ask.
func (n *NodeApi) NamesAdd(name string, consent, newKey bool) (NamesAddedDTO, error) {
	nm, a, err := n.v2NamesApp()
	if err != nil {
		return NamesAddedDTO{}, err
	}
	var allow func(string) error
	if consent {
		allow = n.AllowLinkEntry
	}
	ctx, cancel := v2api.Ctx()
	defer cancel()
	got, err := a.AddByName(ctx, nm.client, name, newKey, allow)
	if err != nil {
		return NamesAddedDTO{}, v2api.Err(err)
	}
	return NamesAddedDTO{Status: got.Status, PeerID: got.Node, MovedVerified: got.MovedVerified}, nil
}

func contactName(c *names.Client, node [32]byte) NamesContactDTO {
	m, ok := c.Mark(node)
	if !ok {
		return NamesContactDTO{Status: "ok"}
	}
	checked, moved := m.Shown()
	return NamesContactDTO{Status: "ok", Name: m.Name, Checked: unix(checked), Moved: moved}
}

// NamesOfContact is the name kept beside a contact. Nothing is asked of the server.
func (n *NodeApi) NamesOfContact(peerID string) (NamesContactDTO, error) {
	nm, _, err := n.v2NamesApp()
	if err != nil {
		return NamesContactDTO{}, err
	}
	node, ok := nodeID(peerID)
	if !ok {
		return NamesContactDTO{Status: "ok"}, nil
	}
	return contactName(nm.client, node), nil
}

// NamesCheckContact looks the name of a contact up again, at the user's request.
func (n *NodeApi) NamesCheckContact(peerID string) (NamesContactDTO, error) {
	nm, _, err := n.v2NamesApp()
	if err != nil {
		return NamesContactDTO{}, err
	}
	node, ok := nodeID(peerID)
	if !ok {
		return NamesContactDTO{Status: "ok"}, nil
	}
	ctx, cancel := v2api.Ctx()
	defer cancel()
	_, err = nm.client.Check(ctx, node)
	out := contactName(nm.client, node)
	if err != nil && out.Name != "" {
		if out.Status = names.StatusOf(err); out.Status == "" {
			return NamesContactDTO{}, v2api.Err(err)
		}
	}
	return out, nil
}

// NamesSetWeekly turns the weekly check of contacts' names on or off.
func (n *NodeApi) NamesSetWeekly(on bool) error {
	nm, _, err := n.v2NamesApp()
	if err != nil {
		return err
	}
	return nm.client.SetWeekly(on)
}
