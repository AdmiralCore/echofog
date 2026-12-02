package node

import (
	"context"

	coreNode "github.com/echofog/echofog-core/pkg/node"
)

// v2PendingVPN answers ErrV2NotBuilt for the vpn domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type v2PendingVPN struct{}

func (v2PendingVPN) CheckSites(exitPeerID string, sites []string) ([]coreNode.SiteCheck, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingVPN) ClearVPNHistory() error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) ConnectLastExit() error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) ForgetExit(peer string) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) GetExitFreePeers() []string {
	return nil
}

func (v2PendingVPN) GetExitGatewayStatus() ExitGatewayStatus {
	return ExitGatewayStatus{}
}

func (v2PendingVPN) GetExitPayment() ExitPaymentStatus {
	return ExitPaymentStatus{}
}

func (v2PendingVPN) GetProbeDomains() []string {
	return nil
}

func (v2PendingVPN) GetRelayMarket() []RelayInfo {
	return nil
}

func (v2PendingVPN) GetSavedExits() []SavedExit {
	return nil
}

func (v2PendingVPN) GetSharingStatus() SharingStatus {
	return SharingStatus{}
}

func (v2PendingVPN) GetSiteLists() (SiteLists, error) {
	return SiteLists{}, ErrV2NotBuilt
}

func (v2PendingVPN) GetVPNAutoSwitch() bool {
	return false
}

func (v2PendingVPN) GetVPNHistory() []VPNSession {
	return nil
}

func (v2PendingVPN) GetVPNStatus() (st VPNStatus) {
	return VPNStatus{}
}

func (v2PendingVPN) KillSwitchOn() bool {
	return false
}

func (v2PendingVPN) ListExitNodes() []ExitNode {
	return nil
}

func (v2PendingVPN) PayExit(ctx context.Context, amountUSDT string) (string, error) {
	return "", ErrV2NotBuilt
}

func (v2PendingVPN) ProbeExitNode(peerID string) (ProbeReport, error) {
	return ProbeReport{}, ErrV2NotBuilt
}

func (v2PendingVPN) RefreshExitNodes() (int, error) {
	return 0, ErrV2NotBuilt
}

func (v2PendingVPN) SetAutoPay(enabled bool, chunkUSDT, dailyCapUSDT string) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) SetCustomSites(sites []string) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) SetExitFavorite(peer string, on bool) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) SetExitFreePeers(ids []string) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) SetExitGatewayEnabled(on bool) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) SetExitName(peer, name string) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) SetKillSwitch(on bool) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) SetPayAsset(asset string) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) SetProbeDomains(domains []string) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) SetVPNAutoSwitch(on bool) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) SetWholeComputer(on bool) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) StartSharing(cfg SharingConfig) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) StartVPN(relayPeerID string) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) StartVPNAt(relayPeerID, listen string) error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) StopSharing() error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) StopVPN() error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) StopVPNForSwitch() error {
	return ErrV2NotBuilt
}

func (v2PendingVPN) WholeComputerSupported() bool {
	return false
}
