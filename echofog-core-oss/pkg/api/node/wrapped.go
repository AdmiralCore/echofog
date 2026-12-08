package node

import (
	"encoding/json"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"os"

	"github.com/echofog/echofog-core/internal/v2/wrapped"
)

// Wrapped: the recap of a group for a month or a year, counted on this device from the signed events of the
// conversation log (docs/protocol/v2/wrapped.md). No server, no upload, and nobody is named.

// WrappedDTO is the recap and the state of the "do not show me in recaps" switch.
type WrappedDTO = wrapped.Result

// wrappedSource is the part of *app.App the recap needs; it is separate from v2Messenger so the domain file
// that defines that interface does not have to grow.
type wrappedSource interface {
	ChatWrapped(group, period string, hide bool) (wrapped.Result, error)
}

// ChatWrapped counts the recap of a group for a period ("2026-03" or "2026"). With the local switch on, this
// account's own events are left out of it.
func (n *NodeApi) ChatWrapped(groupID, period string) (WrappedDTO, error) {
	b, ok := n.chatDomain().(*v2api.MsgBackend)
	if !ok {
		return WrappedDTO{}, ErrV2NotBuilt
	}
	src, ok := b.App().(wrappedSource)
	if !ok {
		return WrappedDTO{}, ErrV2NotBuilt
	}
	r, err := src.ChatWrapped(groupID, period, n.wrappedHidden())
	return r, v2Err(err)
}

// WrappedHidden reports the local "do not show me in recaps" switch.
func (n *NodeApi) WrappedHidden() (bool, error) {
	if n.node == nil || n.node.Cfg == nil {
		return false, errNoChat
	}
	return n.wrappedHidden(), nil
}

// SetWrappedHidden stores the local switch; it takes effect at once and survives a restart.
func (n *NodeApi) SetWrappedHidden(on bool) error {
	if n.node == nil || n.node.Cfg == nil {
		return errNoChat
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return saveSettingsLocked(n.node.Cfg, func(p *persistedSettings) { p.HideWrapped = on })
}

func (n *NodeApi) wrappedHidden() bool {
	if n.node == nil || n.node.Cfg == nil {
		return false
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	raw, err := os.ReadFile(settingsPath(n.node.Cfg))
	if err != nil {
		return false
	}
	var p persistedSettings
	if json.Unmarshal(raw, &p) != nil {
		return false
	}
	return p.HideWrapped
}
