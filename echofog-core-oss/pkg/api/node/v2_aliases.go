package node

import "github.com/echofog/echofog-core/pkg/api/v2api"

// What moved to v2api keeps its old names here, so that the facade and its tests read as before.
type (
	v2LinkState  = v2api.LinkState
	v2LinkStatus = v2api.LinkStatus
	v2Keeper     = v2api.Keeper
	v2Entry      = v2api.Entry
	v2EntryHost  = v2api.EntryHost

	v2App            = v2api.AppLayer
	v2EntryScreen    = v2api.EntryScreen
	v2NetBackend     = v2api.NetBackend
	v2ContactBackend = v2api.ContactBackend
	v2PendingNet     = v2api.PendingNet
	v2PendingContact = v2api.PendingContact
	v2PendingChat    = v2api.PendingChat
	v2PendingGroup   = v2api.PendingGroup
	v2PendingFile    = v2api.PendingFile
	v2MsgBackend     = v2api.MsgBackend
	v2UserError      = v2api.UserError
)

const (
	v2LinkOffline      = v2api.LinkOffline
	v2LinkConnecting   = v2api.LinkConnecting
	v2LinkConnected    = v2api.LinkConnected
	v2LinkNoEntry      = v2api.LinkNoEntry
	v2ReasonNetwork    = v2api.ReasonNetwork
	v2ReasonBackground = v2api.ReasonBackground
	v2BootstrapUpdate  = v2api.BootstrapUpdateFile
)

var (
	v2Err = v2api.Err
	v2Ctx = v2api.Ctx

	asContact = v2api.AsContact
	appRef    = v2api.AppRef
)
