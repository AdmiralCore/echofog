package node

import (
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/wallet/tonwallet"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/dto"
)

// A profile's own route is a proxy (Tor among them), anonymous mode or pinned relays of its own:
// each says that this computer's address is not to be shown. Protocol 2 does not hand any of them
// to its runtime yet (EgressFromConfig is not wired), so it fails closed: it starts no network. The
// app still opens, so that the route can be taken off or protocol 1 chosen.

// v2OwnRouteText is what the window is told while protocol 2 has no network for this reason.
const v2OwnRouteText = "В протоколе 2 прокси и Tor пока не поддерживаются: сеть не запущена, чтобы не раскрыть адрес. Отключите прокси или выберите протокол 1"

var errOwnRoute = &v2UserError{Msg: v2OwnRouteText}

// errOwnRouteWallet: the TON servers are reached over plain TCP, which goes past any proxy.
var errOwnRouteWallet = errors.New("own route: the TON wallet does not connect to its servers")

// savedSettings is the settings file as it is written: what does not parse is still in it, though
// loading it leaves it out. Without a readable file it is empty.
func savedSettings(c *config.AppConfig) persistedSettings {
	var p persistedSettings
	raw, err := os.ReadFile(settingsPath(c))
	if err != nil || json.Unmarshal(raw, &p) != nil {
		return persistedSettings{}
	}
	return p
}

// usesOwnRoute says whether the configuration, with what is saved over it, asks for a route of its
// own. Any value counts, one that does not parse too.
func usesOwnRoute(c *config.AppConfig, p persistedSettings) bool {
	proxy, anon := c.Network.Proxy, c.Network.Anonymous
	if p.ProxySet {
		proxy = p.Proxy
	}
	if p.AnonSet {
		anon = p.Anonymous
	}
	return strings.TrimSpace(proxy) != "" || anon != "" || len(c.AntiDPI.PinnedGuards) > 0 || len(p.PinnedGuards) > 0
}

// V2Blocked reports that protocol 2 did not start its network because of the profile's own route.
func (n *NodeApi) V2Blocked() bool { return n.v2blocked.Load() }

// blockV2 leaves protocol 2 without a network and puts in place what the window needs then: empty
// lists, the reason for whatever would dial, and the settings of the route.
func (n *NodeApi) blockV2() {
	n.v2blocked.Store(true)
	cfg := n.node.Cfg
	if cfg.Network.Anonymous == "" || !cfg.Network.AnonWalletDirect {
		tonwallet.SetNetworkGate(func() error { return errOwnRouteWallet })
	}
	// nothing stays attached to a runtime that ran before
	b := chooseBackends(config.ProtocolV2, n)
	b.net = &v2BlockedNet{own: &v2DesktopNet{v2NetBackend: v2api.NewNetBackend(v2api.NetConfig{App: v2BlockedApp{}, Entries: v2DesktopEntries{n}}), api: n}}
	b.contact, b.chat, b.group = v2BlockedContact{}, v2BlockedChat{}, v2BlockedGroup{}
	n.backends = b
	n.Logger.Warn("v2: the profile has its own route (proxy, Tor, anonymous mode or own relay), which protocol 2 does not support yet: the network is not started")
}

// unblockV2 is the start of a runtime: the wallet is as protocol 2 has it.
func (n *NodeApi) unblockV2() {
	n.v2blocked.Store(false)
	tonwallet.SetNetworkGate(nil)
}

// v2BlockedApp stands for the app that does not run. The settings of the route read only what runs
// now, which is nothing; no other method of it is ever called.
type v2BlockedApp struct{ v2App }

func (v2BlockedApp) NetStatus() app.NetStatus { return app.NetStatus{} }

// v2BlockedNet answers the settings of the route as protocol 2 does and everything that would dial
// with the reason.
type v2BlockedNet struct {
	v2PendingBackend
	own *v2DesktopNet
}

func (b *v2BlockedNet) GetProxySettings() (ProxyStatus, error) { return b.own.GetProxySettings() }
func (b *v2BlockedNet) SetProxySettings(proxy, callRoute string) error {
	return b.own.SetProxySettings(proxy, callRoute)
}
func (b *v2BlockedNet) CheckProxy(addr string) error           { return b.own.CheckProxy(addr) }
func (b *v2BlockedNet) GetAnonymity() (AnonymityStatus, error) { return b.own.GetAnonymity() }
func (b *v2BlockedNet) SetAnonymity(mode string, walletDirect bool) error {
	return b.own.SetAnonymity(mode, walletDirect)
}

func (b *v2BlockedNet) GetNetworkStats() NetworkStats {
	return NetworkStats{State: string(v2LinkOffline)}
}
func (b *v2BlockedNet) GetAccessStatus() (AccessStatus, error) { return AccessStatus{}, errOwnRoute }
func (b *v2BlockedNet) SetAccessMode(string) error             { return errOwnRoute }
func (b *v2BlockedNet) GetContactLink() (ContactLinkView, error) {
	return ContactLinkView{}, errOwnRoute
}
func (b *v2BlockedNet) RevokeContactLink() error               { return errOwnRoute }
func (b *v2BlockedNet) ParseInvite(string) (InviteInfo, error) { return InviteInfo{}, errOwnRoute }
func (b *v2BlockedNet) JoinInvite(string) (string, error)      { return "", errOwnRoute }
func (b *v2BlockedNet) AddBootstrapNode(string) error          { return errOwnRoute }

type v2BlockedContact struct{ v2PendingBackend }

func (v2BlockedContact) GetContacts() ([]dto.ContactDTO, error) { return []dto.ContactDTO{}, nil }
func (v2BlockedContact) NewContact(dto.ContactDTO) error        { return errOwnRoute }

type v2BlockedChat struct{ v2PendingBackend }

func (v2BlockedChat) ChatRows() ([]ConversationDTO, error) { return []ConversationDTO{}, nil }

type v2BlockedGroup struct{ v2PendingBackend }

func (v2BlockedGroup) ListGroups() ([]GroupDTO, error) { return []GroupDTO{}, nil }
