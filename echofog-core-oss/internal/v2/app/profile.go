package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Contacts by links and the profile of this account in the direct chats (delivery v3 §5).
//
// Who writes by a personal link is a contact at once. Who writes by the public link waits among the
// new ones: a message request with a mark, no contact, so that calls and presence treat it as a
// stranger, until an answer or AcceptRequest.

// NoticeLinkRequest: somebody wrote by the public link and waits among the new ones.
const NoticeLinkRequest NoticeKind = "link-request"

const (
	keyByLink     = "app/bylink/" // + node: it came by the public link
	keyOwnVersion = "prof/own"    // the version of our profile and the hash it stands for
	keyProfileTo  = "prof/sent/"  // + node: what of ours was sent, for which record of the contact
	keyProfileOf  = "prof/in/"    // + node: the profile of a contact
	// keyHidePresence holds "1" or "0" once the setting was touched
	keyHidePresence = "prof/hide"
	// keyTellAll: a change of the profile still has to go to every contact; kept so that a quit does not lose it
	keyTellAll   = "prof/all"
	profilePause = 30 * time.Second // edits within it make one letter
	// the profile of one that is no contact yet is held in memory so long, and so many of them
	earlyFor = 10 * time.Minute
	maxEarly = 64
)

// profileState is what the sending of the profile keeps between calls.
type profileState struct {
	mu      sync.Mutex // one decision to send at a time
	pending bool       // a change waits for the pause to end
	// early are the profiles that came before their senders were added, by node; neither shown nor kept
	early map[string]earlyProfile
}

type earlyProfile struct {
	p  peerProfile
	at time.Time
}

type ownVersion struct {
	V    uint64 `json:"v"`
	Hash string `json:"h"`
}

type peerProfile struct {
	V      uint64 `json:"v"`
	Name   string `json:"n"`
	Avatar []byte `json:"a,omitempty"`
	Hides  bool   `json:"h,omitempty"`
}

// WatchLinks asks the runtime to say who introduced itself by a link. Whoever builds the node calls
// it once the app is there.
func (a *App) WatchLinks() {
	if rt, ok := a.cfg.Runtime.(interface {
		OnLinkLetter(func([32]byte, bool))
	}); ok {
		rt.OnLinkLetter(a.LinkLetter)
	}
	if due, err := a.cfg.Store.Has([]byte(keyTellAll)); err == nil && due {
		a.contactProfileChanged() // the last run was closed before the pause was over
	}
}

// LinkLetter takes the news that account introduced itself in the queue of a link of ours.
func (a *App) LinkLetter(account [32]byte, public bool) {
	node := hex.EncodeToString(account[:])
	a.cmu.Lock()
	_, err := a.loadContact(node)
	a.cmu.Unlock()
	if !errors.Is(err, ErrNoContact) {
		return // a contact already, or a blocked one
	}
	if !public {
		if err := a.addStranger(node, ""); err != nil {
			slog.Warn("adding the contact of a personal link failed", "err", err)
		}
		return
	}
	if marks, err := a.scanPrefix(keyByLink, 2*MaxRequestChats); err != nil || len(marks) >= 2*MaxRequestChats {
		return // it stays an ordinary request
	}
	if err := a.cfg.Store.Put([]byte(keyByLink+node), []byte{1}); err != nil {
		slog.Warn("marking a request by the public link failed", "err", err)
		return
	}
	a.tell(Notice{Kind: NoticeLinkRequest, Text: "Новое сообщение по ссылке."})
}

// addStranger makes a node that wrote a contact and gives it the profile.
func (a *App) addStranger(node, alias string) error {
	if alias == "" {
		alias = defaultAlias(node)
	}
	a.cmu.Lock()
	err := func() error {
		if _, err := a.loadContact(node); !errors.Is(err, ErrNoContact) {
			return err
		}
		if full, err := a.full(); err != nil {
			return err
		} else if full {
			return ErrTooManyContacts
		}
		return a.saveContact(node, contactRec{Alias: alias, Added: a.cfg.Clock.Now().Unix()})
	}()
	a.cmu.Unlock()
	if err != nil {
		return err
	}
	a.nowContact(node)
	return a.forgetMark(node)
}

// greetNode tells the node that the account is a contact of the user now: what it holds back until
// then (the pass of this node on a session of a space, the exchange of addresses) it may give. Not
// under cmu: the node asks the app about the contact.
func (a *App) greetNode(account string) {
	rt, ok := a.cfg.Runtime.(interface{ GreetContact(node.NodeID) })
	raw, err := hex.DecodeString(account)
	if !ok || err != nil || len(raw) != len(node.NodeID{}) {
		return
	}
	rt.GreetContact(node.NodeID(raw))
}

// nowContact is what follows a stranger that wrote becoming a contact.
func (a *App) nowContact(node string) {
	a.unmarkByLink(node)
	a.greetNode(node)
	a.applyEarly(node)
	a.sendProfile(node)
}

// addedByHand gives the profile to a contact this account added itself. The other side may not have
// added us yet and then drops it, so it is not noted as sent: its first letter gets it again.
func (a *App) addedByHand(node string) {
	a.greetNode(node)
	a.applyEarly(node)
	a.chats.prof.mu.Lock()
	defer a.chats.prof.mu.Unlock()
	a.sendProfileLocked(node, false)
}

func (a *App) byLink(node string) bool {
	ok, err := a.cfg.Store.Has([]byte(keyByLink + node))
	return err == nil && ok
}

func (a *App) unmarkByLink(node string) {
	if err := a.cfg.Store.Delete([]byte(keyByLink + node)); err != nil {
		slog.Warn("erasing the mark of a request by link failed", "err", err)
	}
}

// LinkRequests lists those who wrote by the public link and are no contacts yet, the newest first.
// They are among Requests too: AcceptRequest and DismissRequest work on them.
func (a *App) LinkRequests() ([]ConvEntry, error) {
	reqs, err := a.Requests()
	if err != nil {
		return nil, err
	}
	var out []ConvEntry
	for _, e := range reqs {
		if e.ByLink {
			out = append(out, e)
		}
	}
	return out, nil
}

// answerRequest accepts the message request that is being answered, whichever way it came: the
// answer makes the contact mutual (delivery v3 §5). A dismissed one has no request any more.
func (a *App) answerRequest(ref ChatRef) error {
	if ref.Kind != KindDM {
		return nil
	}
	a.cmu.Lock()
	_, err := a.loadContact(ref.ID)
	a.cmu.Unlock()
	if !errors.Is(err, ErrNoContact) {
		return nil
	}
	if err := a.AcceptRequest(ref.ID, ""); !errors.Is(err, ErrNoContact) {
		return err
	}
	return nil
}

// forgetRequest drops what is kept of how to reach a dismissed stranger.
func (a *App) forgetRequest(node string) {
	a.unmarkByLink(node)
	if id, ok := nodeBytes(node); ok {
		if c, ok := a.cfg.Chat.(interface{ ForgetIntro([32]byte) }); ok {
			c.ForgetIntro(id)
		}
	}
}

// RevokePublicLink revokes the public link: its queue is closed, and, on a node without a listener,
// whoever has the link cannot come in any more. Contacts and those waiting among the new ones stay.
// The next ContactLink has a new queue; the card in the link of a node with a listener stays as it is.
func (a *App) RevokePublicLink(ctx context.Context) error {
	rt, ok := a.cfg.Runtime.(interface{ CloseLinkQueue(string) error })
	if !ok {
		return a.RevokeContactLink(ctx)
	}
	if err := rt.CloseLinkQueue(links.ContactQueue); err != nil {
		return err
	}
	a.dropLinkCard(ctx, links.ContactQueue)
	if err := a.RevokeContactLink(ctx); !errors.Is(err, ErrLinkNotRevocable) {
		return err
	}
	return nil
}

// tell hands a notice to the subscribers.
func (a *App) tell(n Notice) {
	a.ntc.mu.Lock()
	subs := make([]*subscriber, 0, len(a.ntc.subs))
	for s := range a.ntc.subs {
		subs = append(subs, s)
	}
	a.ntc.mu.Unlock()
	for _, s := range subs {
		s.fn(n)
	}
}

// currentProfile is the profile to send with its version; nil when there is nothing to tell: no name
// and the presence setting never touched. A picture the message does not take is left out.
func (a *App) currentProfile() *chatpb.Profile {
	own := a.ownProfile()
	hide, set := a.hideSetting()
	if own.Name == "" && !set {
		return nil
	}
	p := &chatpb.Profile{Version: 1, Name: own.Name, Avatar: own.Avatar, HidesPresence: hide}
	if !validProfile(p) {
		p.Avatar = nil
		if !validProfile(p) {
			return nil
		}
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%t\x00%s\x00%s", p.HidesPresence, p.Name, p.Avatar)))
	var v ownVersion
	if raw, err := a.cfg.Store.Get([]byte(keyOwnVersion)); err == nil {
		_ = json.Unmarshal(raw, &v)
	}
	if h := hex.EncodeToString(sum[:]); h != v.Hash {
		// above the last one, and above what an earlier installation of this account may have sent
		v = ownVersion{V: max(v.V+1, uint64(a.cfg.Clock.Now().UnixMilli())), Hash: h}
		raw, err := json.Marshal(v)
		if err != nil || a.cfg.Store.Put([]byte(keyOwnVersion), raw) != nil {
			return nil
		}
	}
	p.Version = v.V
	return p
}

func validProfile(p *chatpb.Profile) bool {
	raw, err := objects.Marshal(&chatpb.PersonalMessageProto{Profile: p})
	if err != nil {
		return false
	}
	_, err = chatpb.ParsePersonal(raw)
	return err == nil
}

// sendProfile gives the contact node, that has written or taken us, the profile, unless it has this
// version already. One that has had a profile waits while a change is being gathered; a new one gets
// it at once.
func (a *App) sendProfile(node string) {
	a.chats.prof.mu.Lock()
	defer a.chats.prof.mu.Unlock()
	if a.chats.prof.pending {
		if had, err := a.cfg.Store.Has([]byte(keyProfileTo + node)); err != nil || had {
			return
		}
	}
	a.sendProfileLocked(node, true)
}

// sendProfileLocked sends it; note remembers the version as one the contact has.
func (a *App) sendProfileLocked(node string, note bool) {
	id, ok := nodeBytes(node)
	if !ok || a.cfg.Chat == nil {
		return
	}
	a.cmu.Lock()
	r, err := a.loadContact(node)
	a.cmu.Unlock()
	if err != nil || r.Blocked {
		return
	}
	p := a.currentProfile()
	if p == nil {
		return
	}
	key, want := []byte(keyProfileTo+node), fmt.Sprintf("%d:%d", r.Added, p.Version)
	if had, err := a.cfg.Store.Get(key); err == nil && string(had) == want {
		return
	}
	if _, err := a.cfg.Chat.Send(context.Background(), id, &chatpb.PersonalMessageProto{Profile: p}); err != nil {
		return // the next letter of the contact tries again
	}
	if note {
		_ = a.cfg.Store.Put(key, []byte(want))
	}
}

// contactProfileChanged gathers the edits of profilePause into one letter to every contact. That it is
// due is kept, so that a quit within the pause does not lose it.
func (a *App) contactProfileChanged() {
	a.chats.prof.mu.Lock()
	defer a.chats.prof.mu.Unlock()
	if err := a.cfg.Store.Put([]byte(keyTellAll), []byte{1}); err != nil {
		slog.Warn("noting that the profile is to be told failed", "err", err)
	}
	if a.chats.prof.pending {
		return
	}
	a.chats.prof.pending = true
	flush := func() {
		a.chats.prof.mu.Lock()
		defer a.chats.prof.mu.Unlock()
		a.chats.prof.pending = false
		contacts, err := a.Contacts()
		if err != nil {
			slog.Warn("sending the changed profile failed", "err", err)
			return
		}
		for _, c := range contacts {
			// one that never showed it has us is sent it without a note: see addedByHand
			had, err := a.cfg.Store.Has([]byte(keyProfileTo + c.Node))
			a.sendProfileLocked(c.Node, err == nil && had)
		}
		if err := a.cfg.Store.Delete([]byte(keyTellAll)); err != nil {
			slog.Warn("erasing the mark of a profile to be told failed", "err", err)
		}
	}
	if a.cfg.ReadAfter != nil {
		a.cfg.ReadAfter(profilePause, flush)
		return
	}
	time.AfterFunc(profilePause, flush)
}

// takeProfile keeps the profile of a contact, or of one that came by the public link, when it is
// newer than the one kept. Its form is checked with the message. That of one not added yet is held
// back: the other side may have added us first.
func (a *App) takeProfile(from [32]byte, p *chatpb.Profile) {
	node := hex.EncodeToString(from[:])
	if len(p.GetAvatar()) > chatpb.MaxAvatar || !validProfile(p) {
		return
	}
	got := peerProfile{V: p.GetVersion(), Name: p.GetName(), Avatar: p.GetAvatar(), Hides: p.GetHidesPresence()}
	a.chats.prof.mu.Lock() // before the look at the contacts: adding must not pass between it and the holding
	defer a.chats.prof.mu.Unlock()
	if err := a.contactOK(from); err != nil && !a.byLink(node) {
		if errors.Is(err, ErrNoContact) {
			a.holdEarly(node, got)
		}
		return
	}
	a.keepProfile(node, got)
}

// holdEarly remembers the profile of one that is no contact; the oldest goes when there are too many.
// The caller holds prof.mu.
func (a *App) holdEarly(node string, p peerProfile) {
	st := &a.chats.prof
	if old, ok := st.early[node]; ok && p.V <= old.p.V {
		return
	} else if !ok && len(st.early) >= maxEarly {
		oldest := ""
		for n, e := range st.early {
			if oldest == "" || e.at.Before(st.early[oldest].at) {
				oldest = n
			}
		}
		delete(st.early, oldest)
	}
	if st.early == nil {
		st.early = map[string]earlyProfile{}
	}
	st.early[node] = earlyProfile{p: p, at: a.cfg.Clock.Now()}
}

// applyEarly keeps the profile that was held for a node that has just been added.
func (a *App) applyEarly(node string) {
	a.chats.prof.mu.Lock()
	defer a.chats.prof.mu.Unlock()
	e, ok := a.chats.prof.early[node]
	delete(a.chats.prof.early, node)
	if ok && a.cfg.Clock.Now().Sub(e.at) <= earlyFor {
		a.keepProfile(node, e.p)
	}
}

// keepProfile writes the profile of a node down when it is newer than the one kept; the caller holds
// prof.mu.
func (a *App) keepProfile(node string, p peerProfile) {
	if old, ok := a.profileOf(node); ok && p.V <= old.V {
		return
	}
	raw, err := json.Marshal(p)
	if err == nil {
		err = a.cfg.Store.Put([]byte(keyProfileOf+node), raw)
	}
	if err != nil {
		slog.Warn("keeping the profile of a contact failed", "err", err)
	}
}

func (a *App) profileOf(node string) (peerProfile, bool) {
	var p peerProfile
	raw, err := a.cfg.Store.Get([]byte(keyProfileOf + node))
	return p, err == nil && json.Unmarshal(raw, &p) == nil
}

// ContactProfile is the name and the picture a contact gave of itself.
func (a *App) ContactProfile(node string) (name string, avatar []byte, ok bool) {
	p, ok := a.profileOf(node)
	return p.Name, p.Avatar, ok
}

// hideSetting is the setting "do not show my presence" and whether it was ever set: from then on the
// profile goes to the contacts also without a name, so that turning it off reaches them.
func (a *App) hideSetting() (on, set bool) {
	v, err := a.cfg.Store.Get([]byte(keyHidePresence))
	return err == nil && string(v) == "1", err == nil
}

// HidePresence reports whether this account asks its contacts not to show when it is online.
func (a *App) HidePresence() bool {
	on, _ := a.hideSetting()
	return on
}

// SetHidePresence sets that and tells all contacts with the profile. Delivery receipts go as before,
// and "read" is told only of what was opened (ChatMarkRead), as always.
func (a *App) SetHidePresence(on bool) error {
	if changed, err := a.storeHidePresence(on); err != nil || !changed {
		return err
	}
	a.contactProfileChanged()
	return nil
}

// storeHidePresence keeps the setting and that it has to be told, under the lock of the sending: a
// round of letters that is going out erases the mark, and must not take this one with it.
func (a *App) storeHidePresence(on bool) (changed bool, err error) {
	a.chats.prof.mu.Lock()
	defer a.chats.prof.mu.Unlock()
	if was, set := a.hideSetting(); was == on && (set || !on) {
		return false, nil
	}
	v := "0"
	if on {
		v = "1"
	}
	if err := a.cfg.Store.Put([]byte(keyHidePresence), []byte(v)); err != nil {
		return false, err
	}
	return true, a.cfg.Store.Put([]byte(keyTellAll), []byte{1})
}

// ContactHidesPresence reports whether a contact asks not to be shown as online or last seen.
func (a *App) ContactHidesPresence(node string) bool {
	p, ok := a.profileOf(node)
	return ok && p.Hides
}
