package v2api

import (
	"github.com/echofog/echofog-core/pkg/dto"
)

// v2PendingNet answers ErrV2NotBuilt for the net domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type v2PendingNet struct{}

func (v2PendingNet) AddBootstrapNode(entry string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) AddRelay(link string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) CheckProxy(addr string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) ConnectToPeer(addr string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) CreatePass(r PassRequest) (PassView, error) {
	return PassView{}, ErrV2NotBuilt
}

func (v2PendingNet) DeletePass(id string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) ExtendPass(id string, r PassRequest) (PassView, error) {
	return PassView{}, ErrV2NotBuilt
}

func (v2PendingNet) ForgetInvite(peerID string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) GetAccessStatus() (AccessStatus, error) {
	return AccessStatus{}, ErrV2NotBuilt
}

func (v2PendingNet) GetAnonymity() (AnonymityStatus, error) {
	return AnonymityStatus{}, ErrV2NotBuilt
}

func (v2PendingNet) GetBootstrapNodes() (BootstrapStatus, error) {
	return BootstrapStatus{}, ErrV2NotBuilt
}

func (v2PendingNet) GetGuardStatus() (GuardStatus, error) {
	return GuardStatus{}, ErrV2NotBuilt
}

func (v2PendingNet) GetNetworkStats() NetworkStats {
	return NetworkStats{}
}

func (v2PendingNet) GetPass(id string) (PassView, error) {
	return PassView{}, ErrV2NotBuilt
}

func (v2PendingNet) GetPeers() []dto.PeerDTO {
	return nil
}

func (v2PendingNet) GetProxySettings() (ProxyStatus, error) {
	return ProxyStatus{}, ErrV2NotBuilt
}

func (v2PendingNet) GetRelaySettings() (RelaySettingsDTO, error) {
	return RelaySettingsDTO{}, ErrV2NotBuilt
}

func (v2PendingNet) GetRelayStatus() (RelayStatus, error) {
	return RelayStatus{}, ErrV2NotBuilt
}

func (v2PendingNet) JoinInvite(link string) (string, error) {
	return "", ErrV2NotBuilt
}

func (v2PendingNet) ListPasses() ([]PassView, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingNet) MeasureUploadCapacity() (int, error) {
	return 0, ErrV2NotBuilt
}

func (v2PendingNet) OnPeerState(cb func(PeerStateDTO)) func() {
	return nil
}

func (v2PendingNet) ParseInvite(link string) (InviteInfo, error) {
	return InviteInfo{}, ErrV2NotBuilt
}

func (v2PendingNet) PeerDiscoveryHandler() <-chan dto.PeerDTO {
	return closedChannel[dto.PeerDTO]()
}

func (v2PendingNet) PinGuard(entry string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) RemoveBootstrapNode(entry string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) RemoveJoinedPeer(peerID string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) RemovePassDevice(id, peerID string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) GetContactLink() (ContactLinkView, error) {
	return ContactLinkView{}, ErrV2NotBuilt
}

func (v2PendingNet) RevokeContactLink() error {
	return ErrV2NotBuilt
}

func (v2PendingNet) RevokePass(id string) (PassView, error) {
	return PassView{}, ErrV2NotBuilt
}

func (v2PendingNet) RotateAccessSecret() (string, error) {
	return "", ErrV2NotBuilt
}

func (v2PendingNet) SetAccessMode(mode string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) SetAnonymity(mode string, walletDirect bool) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) SetGuardMode(mode string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) SetProxySettings(proxy, callRoute string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) SetRelaySettings(r RelaySettingsDTO) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) StartLocalDiscovery(myAlias string) {
}

func (v2PendingNet) StartVPNVia(target string) error {
	return ErrV2NotBuilt
}

func (v2PendingNet) StopLocalDiscovery() {
}

func (v2PendingNet) UnpinGuard(entry string) error {
	return ErrV2NotBuilt
}
