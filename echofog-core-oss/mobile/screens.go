package mobile

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/mobile/internal/bridge"
)

// The allow list of the page: what the screens of a first run call, and nothing else
// (docs/design/android-client.md §2.2). The country and entry node methods have the names and shapes
// of the desktop's App, so its two cards work unchanged. The Phone ones are for a short screen of
// contacts and messages that stands in until the desktop's chat screens can (E19-2) and goes then.
// No method takes or gives a phrase, a key or a path.

// historyLimit bounds the messages the short screen reads.
const historyLimit = 100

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
}

type phoneContact struct {
	Node  string `json:"node"`
	Alias string `json:"alias"`
}

type phoneMessage struct {
	ID   string `json:"id"`
	Mine bool   `json:"mine"`
	Text string `json:"text"`
	TS   int64  `json:"ts"`
}

// screenMethods builds the allow list over this node.
func (i *instance) screenMethods() (*bridge.Table, error) {
	return bridge.New(map[string]any{
		"GetCountry":          i.getCountry,
		"SetCountry":          i.pageSetCountry,
		"GetBootstrapNodes":   i.getBootstrapNodes,
		"AddBootstrapNode":    i.addBootstrapNode,
		"RemoveBootstrapNode": i.removeBootstrapNode,
		"CheckBootstrapNode":  i.checkBootstrapNode,
		"PhoneSelf":           i.phoneSelf,
		"PhoneContactLink":    i.phoneContactLink,
		"PhoneContacts":       i.phoneContacts,
		"PhoneAddContact":     i.phoneAddContact,
		"PhoneHistory":        i.phoneHistory,
		"PhoneSend":           i.phoneSend,
	})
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

// keptLine is the line kept as the entry node, whether it still reads or not; "" when there is none.
func (i *instance) keptLine() string {
	raw, err := i.store.Store(mobileNS).Get([]byte(entryKey))
	if err != nil {
		return ""
	}
	return string(raw)
}

func (i *instance) getBootstrapNodes() (bootstrapStatus, error) {
	st := bootstrapStatus{BuiltIn: []entryNode{}, Custom: []entryNode{}, Protocol: 2, Peers: len(i.app.NetStatus().Peers)}
	line := i.keptLine()
	if line == "" {
		return st, nil
	}
	// A line that no longer reads (the card of a link expires) names nothing the keeper can dial. It
	// is shown as not connected, so that the user sees it and can replace or remove it.
	n := entryNode{Link: line, Enabled: true, Kind: "card"}
	if e, dev, ok := i.keptEntry(); ok {
		n.PeerID = hex.EncodeToString(dev[:])
		if e.Kind == bootstrap.KindDevice {
			n.Kind = "device"
			if e.Addr != nil {
				n.Addr = hostPort(e.Addr.GetHost(), e.Addr.GetPort())
			}
		}
		n.Connected = i.sessionWith(dev)
	}
	st.Custom = append(st.Custom, n)
	return st, nil
}

// addBootstrapNode keeps the line as the entry node, in place of the one before, and lets the keeper
// dial it: as on the desktop, a node that does not answer now stays and is tried again.
func (i *instance) addBootstrapNode(line string) error {
	if _, _, err := i.oneEntry(line); err != nil {
		return err
	}
	if err := i.keepEntry(line); err != nil {
		return err
	}
	i.wakeKeeper()
	return nil
}

// removeBootstrapNode forgets the entry node if it is this line; a live session stays.
func (i *instance) removeBootstrapNode(line string) error {
	if kept := i.keptLine(); kept == "" || kept != strings.TrimSpace(line) {
		return nil
	}
	return i.store.Store(mobileNS).Delete([]byte(entryKey))
}

// checkBootstrapNode dials the kept entry node, and no other line: the call is not confirmed, a dial
// of a named line passes the country policy, and the line chooses the address and the name asked for.
func (i *instance) checkBootstrapNode(ctx context.Context, line string) (bool, error) {
	e, _, ok := i.keptEntry()
	if !ok || e.Line != strings.TrimSpace(line) {
		return false, errors.New("Проверить можно только добавленный узел входа")
	}
	e.Listed = true // the user's own line names an entry node
	return bootstrap.New(i.rt, []bootstrap.Entry{e}, i.rt.Clock().Now).Check(ctx, e), nil
}

// userError is the app layer's text for a person.
func userError(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(app.UserMessage(err))
}

func (i *instance) phoneSelf() string {
	nd := i.account.NodeID()
	return hex.EncodeToString(nd[:])
}

func (i *instance) phoneContactLink(ctx context.Context) (string, error) {
	st, err := i.app.AccessStatus(ctx)
	switch {
	case err != nil:
		return "", userError(err)
	case st.Link != "":
		return st.Link, nil
	case st.LinkError != "":
		return "", errors.New(st.LinkError)
	}
	return "", userError(node.ErrLinkNotRegistered)
}

func (i *instance) phoneContacts() ([]phoneContact, error) {
	cs, err := i.app.Contacts()
	if err != nil {
		return nil, userError(err)
	}
	out := make([]phoneContact, 0, len(cs))
	for _, c := range cs {
		out = append(out, phoneContact{Node: c.Node, Alias: c.Alias})
	}
	return out, nil
}

func (i *instance) phoneAddContact(ctx context.Context, link string) (phoneContact, error) {
	c, err := i.app.AddByLink(ctx, strings.TrimSpace(link))
	if err != nil {
		return phoneContact{}, userError(err)
	}
	return phoneContact{Node: c.Node, Alias: c.Alias}, nil
}

// phoneHistory returns the latest messages of the chat with a contact, oldest first.
func (i *instance) phoneHistory(ctx context.Context, nodeID string) ([]phoneMessage, error) {
	p, err := i.app.ChatHistory(ctx, app.ChatRef{Kind: "dm", ID: nodeID}, "", historyLimit)
	switch {
	case errors.Is(err, app.ErrNoChat): // nothing was said yet
		return []phoneMessage{}, nil
	case err != nil:
		return nil, userError(err)
	}
	out := make([]phoneMessage, 0, len(p.Messages))
	for _, m := range p.Messages {
		if !m.Deleted {
			out = append(out, phoneMessage{ID: m.ID, Mine: m.Mine, Text: m.Text, TS: m.TS})
		}
	}
	slices.Reverse(out)
	return out, nil
}

func (i *instance) phoneSend(ctx context.Context, nodeID, text string) error {
	if strings.TrimSpace(text) == "" {
		return userError(app.ErrEmptyMessage)
	}
	_, err := i.app.ChatSend(ctx, app.ChatRef{Kind: "dm", ID: nodeID}, app.SendReq{Text: text})
	return userError(err)
}
