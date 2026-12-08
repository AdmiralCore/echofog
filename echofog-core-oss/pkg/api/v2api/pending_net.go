package v2api

import (
	"github.com/echofog/echofog-core/pkg/dto"
)

// PendingNet answers ErrNotBuilt for the net domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type PendingNet struct{}

func (PendingNet) AddBootstrapNode(entry string) error {
	return ErrNotBuilt
}

func (PendingNet) AddRelay(link string) error {
	return ErrNotBuilt
}

func (PendingNet) CheckProxy(addr string) error {
	return ErrNotBuilt
}

func (PendingNet) ConnectToPeer(addr string) error {
	return ErrNotBuilt
}

func (PendingNet) CreatePass(r PassRequest) (PassView, error) {
	return PassView{}, ErrNotBuilt
}

func (PendingNet) DeletePass(id string) error {
	return ErrNotBuilt
}

func (PendingNet) ExtendPass(id string, r PassRequest) (PassView, error) {
	return PassView{}, ErrNotBuilt
}

func (PendingNet) ForgetInvite(peerID string) error {
	return ErrNotBuilt
}

func (PendingNet) GetAccessStatus() (AccessStatus, error) {
	return AccessStatus{}, ErrNotBuilt
}

func (PendingNet) GetAnonymity() (AnonymityStatus, error) {
	return AnonymityStatus{}, ErrNotBuilt
}

func (PendingNet) GetBootstrapNodes() (BootstrapStatus, error) {
	return BootstrapStatus{}, ErrNotBuilt
}

func (PendingNet) GetGuardStatus() (GuardStatus, error) {
	return GuardStatus{}, ErrNotBuilt
}

func (PendingNet) GetNetworkStats() NetworkStats {
	return NetworkStats{}
}

func (PendingNet) GetPass(id string) (PassView, error) {
	return PassView{}, ErrNotBuilt
}

func (PendingNet) GetPeers() []dto.PeerDTO {
	return nil
}

func (PendingNet) GetProxySettings() (ProxyStatus, error) {
	return ProxyStatus{}, ErrNotBuilt
}

func (PendingNet) GetRelaySettings() (RelaySettingsDTO, error) {
	return RelaySettingsDTO{}, ErrNotBuilt
}

func (PendingNet) GetRelayStatus() (RelayStatus, error) {
	return RelayStatus{}, ErrNotBuilt
}

func (PendingNet) JoinInvite(link string) (string, error) {
	return "", ErrNotBuilt
}

func (PendingNet) ListPasses() ([]PassView, error) {
	return nil, ErrNotBuilt
}

func (PendingNet) MeasureUploadCapacity() (int, error) {
	return 0, ErrNotBuilt
}

func (PendingNet) OnPeerState(cb func(PeerStateDTO)) func() {
	return nil
}

func (PendingNet) ParseInvite(link string) (InviteInfo, error) {
	return InviteInfo{}, ErrNotBuilt
}

func (PendingNet) PeerDiscoveryHandler() <-chan dto.PeerDTO {
	return ClosedChannel[dto.PeerDTO]()
}

func (PendingNet) PinGuard(entry string) error {
	return ErrNotBuilt
}

func (PendingNet) RemoveBootstrapNode(entry string) error {
	return ErrNotBuilt
}

func (PendingNet) ForgetRemembered(id string) error {
	return ErrNotBuilt
}

func (PendingNet) RemoveJoinedPeer(peerID string) error {
	return ErrNotBuilt
}

func (PendingNet) RemovePassDevice(id, peerID string) error {
	return ErrNotBuilt
}

func (PendingNet) GetContactLink() (ContactLinkView, error) {
	return ContactLinkView{}, ErrNotBuilt
}

func (PendingNet) RevokeContactLink() error {
	return ErrNotBuilt
}

func (PendingNet) RevokePass(id string) (PassView, error) {
	return PassView{}, ErrNotBuilt
}

func (PendingNet) GetDeviceState() (DeviceStateDTO, error) {
	return DeviceStateDTO{}, ErrNotBuilt
}

func (PendingNet) GetDevices() ([]DeviceDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingNet) LinkDeviceScan(text string) (string, error) {
	return "", ErrNotBuilt
}

func (PendingNet) LinkDeviceConfirm(yes bool, code, password string) error {
	return ErrNotBuilt
}

func (PendingNet) MakeDevicePrimary() error {
	return ErrNotBuilt
}

func (PendingNet) TakeOverAccount(password string) error {
	return ErrNotBuilt
}

func (PendingNet) RotateAccessSecret() (string, error) {
	return "", ErrNotBuilt
}

func (PendingNet) SetAccessMode(mode string) error {
	return ErrNotBuilt
}

func (PendingNet) SetAnonymity(mode string, walletDirect bool) error {
	return ErrNotBuilt
}

func (PendingNet) SetGuardMode(mode string) error {
	return ErrNotBuilt
}

func (PendingNet) SetProxySettings(proxy, callRoute string) error {
	return ErrNotBuilt
}

func (PendingNet) SetRelaySettings(r RelaySettingsDTO) error {
	return ErrNotBuilt
}

func (PendingNet) StartLocalDiscovery(myAlias string) {
}

func (PendingNet) StartVPNVia(target string) error {
	return ErrNotBuilt
}

func (PendingNet) StopLocalDiscovery() {
}

func (PendingNet) UnpinGuard(entry string) error {
	return ErrNotBuilt
}

func (PendingNet) RevokeDevice(id string) error {
	return ErrNotBuilt
}
