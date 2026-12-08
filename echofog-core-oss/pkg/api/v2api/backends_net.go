package v2api

import (
	"context"
	"encoding/hex"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/contacts"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/dto"
)

// AppLayer is the part of *app.App the protocol 2 network and contacts backends use (T11.2).
type AppLayer interface {
	AccessStatus(ctx context.Context) (app.AccessStatus, error)
	SetMode(m app.Mode) error
	Invite(ctx context.Context, r app.InviteRequest) (app.Invitation, error)
	Passes(ctx context.Context) ([]app.PassView, error)
	ExtendPass(ctx context.Context, id string, days float64) (app.PassView, error)
	RevokePass(ctx context.Context, id string) (app.PassView, error)
	RotateAccessKeys(ctx context.Context) error
	DeviceState() app.DeviceState
	Devices() []app.DeviceView
	LinkScan(text string) (string, error)
	LinkConfirm(ctx context.Context, yes bool, code, password string) error
	MakeDevicePrimary() error
	TakeOverAccount(password string) error
	RevokeDevice(id string) error
	Preview(text string) (app.LinkInfo, error)
	AddByLink(ctx context.Context, text string) (app.Contact, error)
	Contacts() ([]app.Contact, error)
	SetAlias(node, alias string) error
	DeleteContact(node string) error
	Block(node string) error
	BlockedList() ([]app.BlockedEntry, error)
	Unblock(node string) error
	Requests() ([]app.ConvEntry, error)
	AcceptRequest(node, alias string) error
	DismissRequest(node string) error
	DismissRequests() (int, error)
	NetStatus() app.NetStatus
	Report() string
	Subscribe(fn func(app.Notice)) (cancel func())
	LastUpdate() *app.UpdateView
}

var _ AppLayer = (*app.App)(nil)

// NetBackend is the protocol 2 network and access backend. The methods the app layer does not
// have yet answer ErrNotBuilt through the embedded pending backend.
type NetBackend struct {
	PendingNet
	app AppLayer
	// entries is the entry-node screen: the user's list and where the signed list comes from. The
	// desktop keeps both in node.json and the release manager; a phone has its own (E19-2).
	entries EntryScreen
	// link reports the connection state of the keeper; nil falls back to the app's session count.
	link func() LinkStatus
	// check says whether the runtime can run in a mode; restart rebuilds it from the saved settings
	// (T11.7). Both nil: the mode applies at the next start.
	check   func(app.Mode) error
	restart func() error
}

// NetConfig is what a host gives the network backend.
type NetConfig struct {
	App AppLayer
	// Entries is the entry-node screen; nil answers ErrNotBuilt.
	Entries EntryScreen
	// Link reports the connection state of the keeper; nil falls back to the app's session count.
	Link func() LinkStatus
	// Check says whether the runtime can run in a mode, Restart rebuilds it from the saved settings. Both nil:
	// the mode applies at the next start.
	Check   func(app.Mode) error
	Restart func() error
}

// NewNetBackend is the network and access backend over the app layer.
func NewNetBackend(c NetConfig) *NetBackend {
	return &NetBackend{app: c.App, entries: c.Entries, link: c.Link, check: c.Check, restart: c.Restart}
}

// NewContactBackend is the contacts backend over the app layer.
func NewContactBackend(a AppLayer) *ContactBackend { return &ContactBackend{app: a} }

// NetStatus is what the runtime says of the network now; false when no app layer is attached.
func (b *NetBackend) NetStatus() (app.NetStatus, bool) {
	if b == nil || b.app == nil {
		return app.NetStatus{}, false
	}
	return b.app.NetStatus(), true
}

// EntryScreen is the entry-node screen of the settings, the part of the network domain that depends on
// where the host keeps the list.
type EntryScreen interface {
	// BootstrapNodes is the screen: the built-in and the user's entries, who is connected; peers is the
	// number of peers the runtime has.
	BootstrapNodes(peers int) (BootstrapStatus, error)
	// AddBootstrapNode keeps one of the user's entries and dials it at once.
	AddBootstrapNode(line string) error
	// RemoveBootstrapNode forgets one of the user's entries.
	RemoveBootstrapNode(line string) error
	// ForgetRemembered forgets a remembered node by its ID, or all of them for "".
	ForgetRemembered(id string) error
}

// ContactBackend is the protocol 2 contacts backend.
type ContactBackend struct {
	PendingContact
	app AppLayer
}

func (b *NetBackend) GetAccessStatus() (AccessStatus, error) {
	ctx, cancel := Ctx()
	defer cancel()
	st, err := b.app.AccessStatus(ctx)
	if err != nil {
		return AccessStatus{}, Err(err)
	}
	out := AccessStatus{Mode: string(st.Mode), NextMode: string(st.NextMode), Link: st.Link, WebLink: st.WebLink,
		LinkError: st.LinkError, Network: "echofog-v2", Joined: []JoinedPeer{}}
	for _, j := range st.Joined {
		out.Joined = append(out.Joined, JoinedPeer{PeerID: j.Pass, JoinedAt: j.JoinedAt.Unix(), Connected: j.Connected})
	}
	return out, nil
}

// contactLinkApp is the part of the app behind the permanent contact link.
type contactLinkApp interface {
	ContactLink(ctx context.Context) (*links.Link, error)
	RevokeContactLink(ctx context.Context) error
}

func (b *NetBackend) GetContactLink() (ContactLinkView, error) {
	a, ok := b.app.(contactLinkApp)
	if !ok {
		return ContactLinkView{}, ErrNotBuilt
	}
	ctx, cancel := Ctx()
	defer cancel()
	l, err := a.ContactLink(ctx)
	if err != nil {
		return ContactLinkView{}, Err(err)
	}
	return ContactLinkView{Link: l.URL, WebLink: l.Web, ExpiresAt: l.Expires.Unix(), FullLink: l.Full, FullWebLink: l.FullWeb, ShortPending: l.ShortPending}, nil
}

func (b *NetBackend) RevokeContactLink() error {
	a, ok := b.app.(contactLinkApp)
	if !ok {
		return ErrNotBuilt
	}
	ctx, cancel := Ctx()
	defer cancel()
	return Err(a.RevokeContactLink(ctx))
}

// SetAccessMode saves the mode for the next start. The desktop offers public and hidden.
func (b *NetBackend) SetAccessMode(mode string) error {
	switch m := app.Mode(strings.TrimSpace(mode)); m {
	case app.ModePublic, app.ModeHidden:
		if b.check != nil {
			if err := b.check(m); err != nil {
				return err
			}
		}
		st, err := b.app.AccessStatus(context.Background())
		if err != nil {
			return Err(err)
		}
		if err := b.app.SetMode(m); err != nil {
			return Err(err)
		}
		// a changed mode applies by a restart of the runtime: the cards and the listeners are built once
		if b.restart != nil && st.Mode != m {
			if err := b.restart(); err != nil {
				return &UserError{Msg: "Не удалось перезапустить сеть в новом режиме доступа"}
			}
		}
		return nil
	}
	return &UserError{Msg: "Этот режим доступа недоступен в протоколе 2"}
}

func (b *NetBackend) ParseInvite(link string) (InviteInfo, error) {
	info, err := b.app.Preview(link)
	if err != nil {
		return InviteInfo{}, Err(err)
	}
	return InviteInfo{PeerID: info.Node, Private: info.Kind == "invitation", Protocol: 2, Server: info.Server}, nil
}

// JoinInvite joins by a link of either kind and returns the contact's node ID.
func (b *NetBackend) JoinInvite(link string) (string, error) {
	ctx, cancel := Ctx()
	defer cancel()
	c, err := b.app.AddByLink(ctx, link)
	if err != nil {
		return "", Err(err)
	}
	return c.Node, nil
}

func (b *NetBackend) GetPeers() []dto.PeerDTO {
	st := b.app.NetStatus()
	out := make([]dto.PeerDTO, 0, len(st.Peers))
	for _, p := range st.Peers {
		out = append(out, dto.PeerDTO{PeerID: p.Device, ShortID: p.Device, ProtocolVersion: 2, IsConnected: true})
	}
	return out
}

func (b *NetBackend) GetNetworkStats() NetworkStats {
	st := b.app.NetStatus()
	ls := LinkStatus{}
	if b.link != nil {
		ls = b.link()
	}
	// The keeper counts only live sessions; the raw table keeps a closed session until the sweep.
	sessions := st.Sessions
	if ls.State != "" {
		sessions = ls.Sessions
	}
	if ls.State == "" {
		if st.Running && sessions > 0 {
			ls.State = LinkConnected
		} else {
			ls.State = LinkOffline
		}
	}
	return NetworkStats{Online: st.Running && sessions > 0, ConnectedPeers: sessions,
		State: string(ls.State), Reason: ls.Reason, Sessions: sessions}
}

// GetGuardStatus reports the route policy class as the mode and the sessions that run through a
// relay as the held guards: v2 has no guard list of the v1 kind.
func (b *NetBackend) GetGuardStatus() (GuardStatus, error) {
	st := b.app.NetStatus()
	return GuardStatus{Mode: st.NetClass, Active: st.Running, Connected: st.Relay, Guards: []GuardServer{}, Pinned: []BootstrapNode{}}, nil
}

func passFromApp(p app.PassView, link string) PassView {
	state := p.State
	if state == "used" {
		state = "used_up"
	}
	v := PassView{ID: p.ID, Link: link, State: state, Created: p.Created.Unix(), MaxDevices: int(p.MaxEntries), Devices: []types.PassDevice{}}
	if !p.AccessExpires.IsZero() {
		v.Expires = p.AccessExpires.Unix()
	} else if !p.LinkExpires.IsZero() {
		v.Expires = p.LinkExpires.Unix()
	}
	return v
}

func (b *NetBackend) ListPasses() ([]PassView, error) {
	ctx, cancel := Ctx()
	defer cancel()
	list, err := b.app.Passes(ctx)
	if err != nil {
		return nil, Err(err)
	}
	out := make([]PassView, 0, len(list))
	for _, p := range list {
		out = append(out, passFromApp(p, ""))
	}
	return out, nil
}

// CreatePass mints an invitation of a hidden node: Days is the access term after the first entry,
// Devices how many people can use the link. The link is shown in the result once.
func (b *NetBackend) CreatePass(r PassRequest) (PassView, error) {
	ctx, cancel := Ctx()
	defer cancel()
	inv, err := b.app.Invite(ctx, app.InviteRequest{Days: r.Days, Entries: uint32(max(r.Devices, 0))})
	if err != nil {
		return PassView{}, Err(err)
	}
	v := PassView{ID: inv.Pass, Link: inv.Link, WebLink: inv.Web, State: "active", Created: time.Now().Unix(),
		Expires: inv.Expires.Unix(), MaxDevices: int(inv.Entries), Label: r.Label, Devices: []types.PassDevice{}}
	return v, nil
}

func (b *NetBackend) ExtendPass(id string, r PassRequest) (PassView, error) {
	ctx, cancel := Ctx()
	defer cancel()
	p, err := b.app.ExtendPass(ctx, id, r.Days)
	if err != nil {
		return PassView{}, Err(err)
	}
	return passFromApp(p, ""), nil
}

func (b *NetBackend) RevokePass(id string) (PassView, error) {
	ctx, cancel := Ctx()
	defer cancel()
	p, err := b.app.RevokePass(ctx, id)
	if err != nil {
		return PassView{}, Err(err)
	}
	return passFromApp(p, ""), nil
}

// RemoveJoinedPeer revokes the pass of somebody who came in (their ID in the list is the pass ID).
func (b *NetBackend) RemoveJoinedPeer(peerID string) error {
	ctx, cancel := Ctx()
	defer cancel()
	_, err := b.app.RevokePass(ctx, peerID)
	return Err(err)
}

// GetDeviceState tells whether this device may write to chats or only reads (MULTIDEVICE-1).
func (b *NetBackend) GetDeviceState() (DeviceStateDTO, error) {
	s := b.app.DeviceState()
	return DeviceStateDTO{Devices: s.Devices, Primary: s.Primary, ReadOnly: s.ReadOnly, Banner: s.Banner, Revoked: s.Revoked, Erase: s.Erase, CanTakeOver: s.CanTakeOver}, nil
}

// GetDevices lists the devices of the account, this one first.
func (b *NetBackend) GetDevices() ([]DeviceDTO, error) {
	list := b.app.Devices()
	out := make([]DeviceDTO, 0, len(list))
	for _, d := range list {
		out = append(out, DeviceDTO{ID: d.ID, Label: d.Label, Primary: d.Primary, This: d.This, Added: d.Added})
	}
	return out, nil
}

// LinkDeviceScan takes the text a new device shows in. The digits are not given to the window: the person reads them on
// the new device and types them for LinkDeviceConfirm.
func (b *NetBackend) LinkDeviceScan(text string) (string, error) {
	_, err := b.app.LinkScan(text)
	return "", Err(err)
}

// LinkDeviceConfirm is the person's answer to "link this device?"; a yes carries the digits typed from its screen.
func (b *NetBackend) LinkDeviceConfirm(yes bool, code, password string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.LinkConfirm(ctx, yes, code, password))
}

// TakeOverAccount makes this device the main one when the old one is gone; the others are removed.
func (b *NetBackend) TakeOverAccount(password string) error {
	return Err(b.app.TakeOverAccount(password))
}

// MakeDevicePrimary makes this device the main one of the account: the others stay listed and only read.
func (b *NetBackend) MakeDevicePrimary() error { return Err(b.app.MakeDevicePrimary()) }

// RotateAccessSecret rotates the masking keys. Nothing secret is returned to the UI.
func (b *NetBackend) RotateAccessSecret() (string, error) {
	ctx, cancel := Ctx()
	defer cancel()
	return "", Err(b.app.RotateAccessKeys(ctx))
}

func (b *ContactBackend) GetContacts() ([]dto.ContactDTO, error) {
	list, err := b.app.Contacts()
	if err != nil {
		return nil, Err(err)
	}
	out := make([]dto.ContactDTO, 0, len(list))
	for _, c := range list {
		if c.Blocked {
			continue
		}
		out = append(out, dto.ContactDTO{PeerID: c.Node, PubKey: c.Node, Alias: c.Alias})
	}
	return out, nil
}

// safetyApp compares accounts: the safety code and the user's mark.
type safetyApp interface {
	Safety(node string) (code string, verified bool, err error)
	SetVerified(node string, on bool) error
}

// ContactSafety is the safety code of me and the contact, and whether it was marked as compared.
func (b *ContactBackend) ContactSafety(peerID string) (dto.SafetyDTO, error) {
	s, ok := b.app.(safetyApp)
	if !ok {
		return dto.SafetyDTO{}, ErrNotBuilt
	}
	code, verified, err := s.Safety(peerID)
	if err != nil {
		return dto.SafetyDTO{}, Err(err)
	}
	return dto.SafetyDTO{Code: code, Verified: verified}, nil
}

// SetContactVerified keeps or takes away the mark that the safety code was compared.
func (b *ContactBackend) SetContactVerified(peerID string, verified bool) error {
	s, ok := b.app.(safetyApp)
	if !ok {
		return ErrNotBuilt
	}
	return Err(s.SetVerified(peerID, verified))
}

// needContactLink answers a key without a link, and the contact link of protocol 1 that carries no
// more than a key: a key does not say where the node is, a card is asked only of a saved contact,
// and a node does not answer that question to a stranger. The names are the ones the window shows.
const needContactLink = "Это ссылка старой версии. Попросите у контакта новую ссылку: «Мой контакт» → «Скопировать ссылку»"

// keyContactApp adds a member of a shared space by its account key.
type keyContactApp interface {
	AddByKey(ctx context.Context, key string) (app.Contact, error)
}

// NewContact adds a contact by its EchoFog link, taken from contact.PubKey. The node ID comes from
// the link (contact.PeerID is not read), and a non-empty alias names the contact.
func (b *ContactBackend) NewContact(contact dto.ContactDTO) error {
	text := strings.TrimSpace(contact.PubKey)
	_, isLink := app.ExtractLink(text)
	byKey, canKey := b.app.(keyContactApp)
	if !isLink {
		if !isContactKey(text) {
			return Err(links.ErrNotLink)
		}
		if !canKey || strings.HasPrefix(text, "fogcontact1:") {
			return &UserError{Msg: needContactLink}
		}
	}
	alias := strings.TrimSpace(contact.Alias)
	if alias != "" {
		// a refused name must not leave a saved contact behind
		if err := app.CheckAlias(alias); err != nil {
			return Err(err)
		}
	}
	ctx, cancel := Ctx()
	defer cancel()
	var c app.Contact
	var err error
	if isLink {
		c, err = b.app.AddByLink(ctx, text)
	} else {
		// a member of a shared space is known by its key: the space tells the way to it
		c, err = byKey.AddByKey(ctx, text)
	}
	if err != nil {
		return Err(err)
	}
	if alias == "" {
		return nil
	}
	return Err(b.app.SetAlias(c.Node, alias))
}

// isContactKey says whether the text is a bare 64-character key or the contact form of protocol 1,
// which carries nothing but a name and such a key.
func isContactKey(text string) bool {
	if strings.HasPrefix(text, "fogcontact1:") {
		return true
	}
	key, err := hex.DecodeString(text)
	return err == nil && len(key) == 32
}

func (b *ContactBackend) SetContactProfile(peerID, alias, avatarBase64 string) error {
	return Err(b.app.SetAlias(peerID, alias))
}

func (b *ContactBackend) DeleteContact(peerID string) error {
	return Err(b.app.DeleteContact(peerID))
}

func (b *ContactBackend) BlockPeer(peerID string) error   { return Err(b.app.Block(peerID)) }
func (b *ContactBackend) UnblockPeer(peerID string) error { return Err(b.app.Unblock(peerID)) }

func (b *ContactBackend) GetBlockedPeers() ([]contacts.Blocked, error) {
	list, err := b.app.BlockedList()
	if err != nil {
		return nil, Err(err)
	}
	out := []contacts.Blocked{}
	for _, c := range list {
		e := contacts.Blocked{PeerID: c.Node, Alias: c.Alias}
		if !c.At.IsZero() {
			e.At = c.At.Unix()
		}
		out = append(out, e)
	}
	return out, nil
}

// GetMessageRequests lists the strangers who wrote. First and Last are both the time of the latest
// message, in seconds as on protocol 1: the time of the first one is not kept apart. Count is what
// is unread, at least one.
func (b *ContactBackend) GetMessageRequests() ([]contacts.Request, error) {
	list, err := b.app.Requests()
	if err != nil {
		return nil, Err(err)
	}
	return requestsOf(list), nil
}

// requestsOf is how the window takes message requests.
func requestsOf(list []app.ConvEntry) []contacts.Request {
	out := []contacts.Request{}
	for _, e := range list {
		at := e.LastTS / 1000
		out = append(out, contacts.Request{PeerID: e.PeerID, PubKey: e.PeerID, First: at, Last: at, Count: max(e.Unread, 1)})
	}
	return out
}

// AcceptMessageRequest makes the stranger behind a request a contact; an empty alias takes the
// default name.
func (b *ContactBackend) AcceptMessageRequest(peerID, alias string) error {
	return Err(b.app.AcceptRequest(peerID, alias))
}

// DismissMessageRequest removes a request without blocking.
func (b *ContactBackend) DismissMessageRequest(peerID string) error {
	return Err(b.app.DismissRequest(peerID))
}

// DismissAllMessageRequests removes every request and reports how many.
func (b *ContactBackend) DismissAllMessageRequests() (int, error) {
	n, err := b.app.DismissRequests()
	return n, Err(err)
}

// GetBootstrapNodes is the entry-node screen of the settings.
func (b *NetBackend) GetBootstrapNodes() (BootstrapStatus, error) {
	if b.entries == nil {
		return BootstrapStatus{}, ErrNotBuilt
	}
	return b.entries.BootstrapNodes(len(b.app.NetStatus().Peers))
}

// AddBootstrapNode saves one of the user's entries and dials it at once. A short link is fetched to its
// full form first: the list keeps what it can read without a network.
func (b *NetBackend) AddBootstrapNode(entry string) error {
	if b.entries == nil {
		return ErrNotBuilt
	}
	if x, ok := b.app.(interface {
		ExpandLink(ctx context.Context, text string) (string, error)
	}); ok {
		ctx, cancel := Ctx()
		defer cancel()
		long, err := x.ExpandLink(ctx, entry)
		if err != nil {
			return Err(err)
		}
		entry = long
	}
	return b.entries.AddBootstrapNode(entry)
}

// RemoveBootstrapNode forgets one of the user's entries.
func (b *NetBackend) RemoveBootstrapNode(entry string) error {
	if b.entries == nil {
		return ErrNotBuilt
	}
	return b.entries.RemoveBootstrapNode(entry)
}

// ForgetRemembered forgets a remembered node, or all of them.
func (b *NetBackend) ForgetRemembered(id string) error {
	if b.entries == nil {
		return ErrNotBuilt
	}
	return b.entries.ForgetRemembered(id)
}

// ConnectionReport of a protocol 2 node is the report of the app layer with the latest problems of the
// log, in the form for publication and in the full one.
func (b *NetBackend) ConnectionReport(appVersion string) ConnectionReport {
	return NewConnectionReport(b.app, appVersion)
}

// RevokeDevice removes a lost device from the account.
func (b *NetBackend) RevokeDevice(id string) error { return Err(b.app.RevokeDevice(id)) }
