package mobile

import (
	"context"
	"encoding/hex"
	"errors"
	"maps"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/mobile/internal/bridge"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// The allow list of the page: the names of the desktop's App that its screens of the first run, of login,
// of contacts and of direct chats call, and nothing else (docs/design/android-bridge-contract.md). The
// answers are the desktop's own DTOs, from the shared backends (pkg/api/v2api). No method takes or gives a
// phrase, a key or a password: the account is made and sealed by the host.

// errEntry is the desktop's text for an entry line that cannot be used (bootstrapErr). The line is
// not repeated: it holds the node's keys.
var errEntry = errors.New("Не получилось прочитать узел входа: проверьте ссылку или строку списка")

type countryStatus struct {
	Protocol int    `json:"protocol"`
	Code     string `json:"code,omitempty"`
	Source   string `json:"source,omitempty"`
	Detected string `json:"detected,omitempty"`
}

type entryNode struct {
	Addr      string `json:"addr"`
	PeerID    string `json:"peerId"`
	Link      string `json:"link"`
	Connected bool   `json:"connected"`
	Enabled   bool   `json:"enabled"`
	Kind      string `json:"kind,omitempty"`
}

type bootstrapStatus struct {
	BuiltIn  []entryNode `json:"builtIn"`
	Custom   []entryNode `json:"custom"`
	Peers    int         `json:"peers"`
	Protocol int         `json:"protocol"`
	// the nodes remembered, as on the desktop
	Remembered    []v2api.RememberedNode `json:"remembered,omitempty"`
	ViaRemembered bool                   `json:"viaRemembered,omitempty"`
}

// screenMethods builds the allow list over this node.
func (i *instance) screenMethods() (*bridge.Table, error) {
	m := map[string]any{
		"GetCountry":          i.getCountry,
		"SetCountry":          i.pageSetCountry,
		"GetBootstrapNodes":   i.getBootstrapNodes,
		"AddBootstrapNode":    i.addBootstrapNode,
		"RemoveBootstrapNode": i.removeBootstrapNode,
		"ForgetRemembered":    i.forgetRemembered,
		"CheckBootstrapNode":  i.checkBootstrapNode,
	}
	maps.Copy(m, i.loginMethods())
	maps.Copy(m, i.chatMethods())
	maps.Copy(m, i.spaceMethods())
	maps.Copy(m, i.fileMethods())
	maps.Copy(m, i.privacyMethods())
	maps.Copy(m, i.userNameMethods())
	maps.Copy(m, i.settingsMethods())
	maps.Copy(m, i.callMethods())
	maps.Copy(m, i.nearbyMethods())
	return bridge.New(m)
}

func (i *instance) getCountry() (countryStatus, error) {
	st := countryStatus{Protocol: 2}
	choice, err := i.chosenCountry()
	if err != nil {
		return st, err
	}
	if len(choice) == 2 {
		choice = strings.ToUpper(choice) // the card's options are upper case
	}
	st.Code = choice
	cc, src := i.rt.OwnCountry()
	st.Detected, st.Source = cc, string(src)
	return st, nil
}

func (i *instance) pageSetCountry(choice string) error {
	err := i.setCountry(choice)
	if errors.Is(err, errCountry) {
		return errors.New("Страна указывается кодом из двух латинских букв или «не указывать»")
	}
	return err
}

// oneEntry parses a line that names one node, which is what can be kept and dialed again; a bare
// address names none.
func (i *instance) oneEntry(line string) (bootstrap.Entry, node.DeviceID, error) {
	es, err := bootstrap.Parse(strings.TrimSpace(line), i.rt.Clock().Now())
	if err != nil || len(es) != 1 {
		return bootstrap.Entry{}, node.DeviceID{}, errEntry
	}
	dev, ok := entryDevice(es[0])
	if !ok {
		return bootstrap.Entry{}, node.DeviceID{}, errEntry
	}
	return es[0], dev, nil
}

func (i *instance) getBootstrapNodes() (bootstrapStatus, error) {
	st := bootstrapStatus{BuiltIn: []entryNode{}, Custom: []entryNode{}, Protocol: 2, Peers: len(i.app.NetStatus().Peers)}
	for _, o := range i.boot.Custom() {
		// A line that no longer reads (the card of a link expires) names nothing the keeper can dial. It
		// is shown as not connected, so that the user sees it and can replace or remove it.
		n := entryNode{Link: o.Entry.Line, Enabled: o.Enabled, Kind: "card"}
		if dev, ok := entryDevice(o.Entry); ok {
			n.PeerID = hex.EncodeToString(dev[:])
			if o.Entry.Kind == bootstrap.KindDevice {
				n.Kind = "device"
				if o.Entry.Addr != nil {
					n.Addr = hostPort(o.Entry.Addr.GetHost(), o.Entry.Addr.GetPort())
				}
			}
			n.Connected = i.sessionWith(dev)
		}
		st.Custom = append(st.Custom, n)
	}
	var memory v2api.BootstrapStatus
	i.entry.FillMemory(&memory)
	st.Remembered, st.ViaRemembered = memory.Remembered, memory.ViaRemembered
	return st, nil
}

// forgetRemembered forgets a remembered node, or all of them for "".
func (i *instance) forgetRemembered(id string) error { return i.entry.ForgetRemembered(id) }

// addBootstrapNode keeps the line among the entry nodes and lets the keeper dial it: as on the
// desktop, a node that does not answer now stays and is tried again.
func (i *instance) addBootstrapNode(line string) error {
	if _, _, err := i.oneEntry(line); err != nil {
		return err
	}
	if _, err := i.boot.AddCustom(line); err != nil {
		return errEntry
	}
	i.wakeKeeper()
	return nil
}

// removeBootstrapNode forgets the entry node of this line; a live session stays.
func (i *instance) removeBootstrapNode(line string) error {
	if err := i.boot.RemoveCustom(line); err != nil {
		return errEntry
	}
	return nil
}

// checkBootstrapNode dials a saved entry node, and no other line: the call is not confirmed, a dial
// of a named line passes the country policy, and the line chooses the address and the name asked for.
func (i *instance) checkBootstrapNode(ctx context.Context, line string) (bool, error) {
	if e, _, err := i.oneEntry(line); err != nil || !i.boot.Listed(e.Line) {
		return false, errors.New("Проверить можно только добавленный узел входа")
	}
	ok, err := i.entry.CheckWith(ctx, line)
	if err != nil {
		return false, errEntry
	}
	return ok, nil
}

// userError is the app layer's text for a person.
func userError(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(app.UserMessage(err))
}
