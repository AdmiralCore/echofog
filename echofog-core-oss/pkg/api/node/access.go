package node

import (
	"context"
	"errors"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"sort"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/network"
	"github.com/echofog/echofog-core/internal/network/access"
	"github.com/echofog/echofog-core/pkg/api/types"
)

type AccessStatus = v2api.AccessStatus

type ContactLinkView = v2api.ContactLinkView

var errContactLinkV2 = errors.New("постоянная ссылка контакта доступна только в протоколе 2")

type JoinedPeer = v2api.JoinedPeer

// GetAccessStatus returns the access mode, the invitation link and who joined with it.
func (n *v1NetBackend) GetAccessStatus() (AccessStatus, error) {
	if n.node == nil || n.node.Access == nil {
		return AccessStatus{}, errors.New("node is not running")
	}
	st := AccessStatus{
		Mode:             n.node.AccessMode(),
		SecretFromConfig: n.node.Cfg.Access.Secret != "",
		Network:          config.NetworkName,
		Joined:           []JoinedPeer{},
	}
	settingsMu.Lock()
	next := n.nextAccessMode
	settingsMu.Unlock()
	if next != "" && next != st.Mode {
		st.NextMode = next
	}
	if link, err := n.node.InviteLink(); err == nil {
		st.Link, st.WebLink = link, access.WebLink(link)
	} else {
		st.LinkError = err.Error()
	}
	for id, at := range n.node.Access.Joined() {
		st.Joined = append(st.Joined, JoinedPeer{PeerID: id.String(), JoinedAt: at, Connected: n.node.Swarm.GetPeer(id) != nil})
	}
	sort.Slice(st.Joined, func(i, j int) bool { return st.Joined[i].JoinedAt > st.Joined[j].JoinedAt })
	return st, nil
}

// SetAccessMode saves the access mode ("public" or "hidden") for the next start of the node, or
// for the coming one when the node has not started yet.
// Isolated is for servers only and is set in the node's configuration.
func (n *v1NetBackend) SetAccessMode(mode string) error {
	if n.node == nil || n.node.Cfg == nil {
		return errors.New("node is not running")
	}
	if mode != config.AccessPublic && mode != config.AccessHidden {
		return errors.New("access mode must be public or hidden")
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	if err := saveSettingsLocked(n.node.Cfg, func(p *persistedSettings) { p.AccessMode = mode }); err != nil {
		return err
	}
	n.nextAccessMode = mode
	if n.node.Swarm == nil {
		// chosen before the node first starts (the welcome screen after registering): it applies
		// to this very start, not only the next one
		n.node.Cfg.Access.Mode = mode
	}
	return nil
}

// GetDeviceState: protocol 1 has one device per account, which always writes.
func (n *v1NetBackend) GetDeviceState() (DeviceStateDTO, error) {
	return DeviceStateDTO{Devices: 1, Primary: true}, nil
}

// GetDevices: protocol 1 has one device per account.
func (n *v1NetBackend) GetDevices() ([]DeviceDTO, error) {
	return []DeviceDTO{{This: true, Primary: true}}, nil
}

var errLinkV2 = errors.New("linking a device is made by protocol 2")

func (n *v1NetBackend) LinkDeviceScan(text string) (string, error) { return "", errLinkV2 }

func (n *v1NetBackend) LinkDeviceConfirm(yes bool, code, password string) error { return errLinkV2 }

// RevokeDevice: protocol 1 has no other device.
func (n *v1NetBackend) RevokeDevice(id string) error { return errLinkV2 }

// TakeOverAccount: nothing to take over on a lone device.
func (n *v1NetBackend) TakeOverAccount(password string) error { return nil }

// MakeDevicePrimary: nothing to do on a lone device.
func (n *v1NetBackend) MakeDevicePrimary() error { return nil }

// RotateAccessSecret makes a new link: the old one stops letting new people in; those who joined
// with it stay until removed.
func (n *v1NetBackend) RotateAccessSecret() (string, error) {
	if n.node == nil {
		return "", errors.New("node is not running")
	}
	return n.node.RotateAccessSecret()
}

// RemoveJoinedPeer takes somebody off the list of those who joined with the link.
func (n *v1NetBackend) RemoveJoinedPeer(peerID string) error {
	if n.node == nil {
		return errors.New("node is not running")
	}
	id, err := types.PeerIDFromString(peerID)
	if err != nil {
		return errors.New("invalid peer id")
	}
	return n.node.RemoveJoined(id)
}

type InviteInfo = v2api.InviteInfo

// ParseInvite reads an invitation link. It tells a link of another network (a fork) and one made
// by a newer app apart from a broken one.
func (n *v1NetBackend) ParseInvite(link string) (InviteInfo, error) {
	inv, err := access.ParseLink(link, config.NetworkName)
	if err != nil {
		return InviteInfo{}, err
	}
	return InviteInfo{PeerID: inv.Peer.String(), Private: inv.Secret != nil, Addrs: len(inv.Addrs), Relays: len(inv.Relays),
		Protocol: inv.Protocol, Server: inv.Server, SNI: inv.SNI}, nil
}

// JoinInvite stores the invitation and connects to the node it names; it returns the node's peer ID.
func (n *v1NetBackend) JoinInvite(link string) (string, error) {
	if n.node == nil || n.node.Swarm == nil {
		return "", errors.New("node is not running")
	}
	inv, err := access.ParseLink(link, config.NetworkName)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(n.node.Ctx, 60*time.Second)
	defer cancel()
	id, err := n.node.JoinInvite(ctx, inv)
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

// ForgetInvite drops the stored invitation to a hidden node.
func (n *v1NetBackend) ForgetInvite(peerID string) error {
	if n.node == nil {
		return errors.New("node is not running")
	}
	id, err := types.PeerIDFromString(peerID)
	if err != nil {
		return errors.New("invalid peer id")
	}
	return n.node.ForgetInvite(id)
}

// linkEntry turns the invitation link of a public node into the address entry the relay and
// bootstrap lists keep, host:port/<peer id> with its SNI and role; anything else is returned as it
// is. A hidden node's link is joined, not listed.
func linkEntry(link string) (string, error) {
	link = strings.TrimSpace(link)
	if !access.IsLink(link) {
		return link, nil
	}
	inv, err := access.ParseLink(link, config.NetworkName)
	if err != nil {
		return "", err
	}
	if inv.Secret != nil {
		return "", errors.New("this is an invitation to a hidden node: join it instead")
	}
	if len(inv.Addrs) == 0 {
		return "", errors.New("the link names no address to reach the node at")
	}
	return network.JoinPeerAddrInfo(inv.Addrs[0], inv.Peer, inv.SNI, inv.Server), nil
}
