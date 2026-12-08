package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/netip"
	"sync"

	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// Nearby contacts on the phone (auto-lan.md §8.2). The rules are v2api.Nearby, as on the desktop. The host
// names the Wi-Fi network (an application cannot read the interfaces itself) and ties the sockets to it: a
// Wi-Fi without internet is not the default network. The host names none while the app is not on screen, so no
// socket is open then.

const nearbyKey = "nearby"

// nearbySettings is what is kept in the sealed store.
type nearbySettings struct {
	Mode     string   `json:"mode,omitempty"`
	Networks []string `json:"networks,omitempty"`
}

// phoneNetwork is what Callbacks.NearbyNetwork says.
type phoneNetwork struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Index   int    `json:"index"`
	Address string `json:"address"`
	Prefix  int    `json:"prefix"`
}

// lanSide is the feature of one instance.
type lanSide struct {
	mu      sync.Mutex // one change of the saved settings at a time
	side    *v2api.Nearby
	feature *node.LAN
}

// nearbyNetwork is the Wi-Fi network the phone is on, while the app is on screen.
func (i *instance) nearbyNetwork() (lan.IfaceInfo, bool) {
	if i.cb == nil || !i.inFront() {
		return lan.IfaceInfo{}, false
	}
	var n phoneNetwork
	if json.Unmarshal([]byte(i.cb.NearbyNetwork()), &n) != nil || n.ID == "" || n.Index <= 0 {
		return lan.IfaceInfo{}, false
	}
	addr, err := netip.ParseAddr(n.Address)
	if err != nil || !addr.Is4() {
		return lan.IfaceInfo{}, false
	}
	prefix, err := addr.Prefix(n.Prefix)
	if err != nil {
		return lan.IfaceInfo{}, false
	}
	// the index of an entry is per interface and family, as the desktop's transport numbers them
	return lan.IfaceInfo{Iface: lan.Iface{Index: n.Index * 2, Addr: addr, Prefixes: []netip.Prefix{prefix}},
		Link: n.Index, Name: n.Name, Up: true, NetID: n.ID}, true
}

func (i *instance) nearbyInterfaces() ([]lan.IfaceInfo, error) {
	if ifc, ok := i.nearbyNetwork(); ok {
		return []lan.IfaceInfo{ifc}, nil
	}
	return nil, nil
}

func (i *instance) nearbySaved(kv store.KV) (nearbySettings, error) {
	var s nearbySettings
	raw, err := kv.Get([]byte(nearbyKey))
	if errors.Is(err, store.ErrNotFound) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(raw, &s)
}

// openNearby makes the application side over the instance; the feature starts with startNearby.
func (i *instance) openNearby(kv store.KV) {
	i.nearby.side = v2api.NewNearby(v2api.LANHost{
		Saved: func() v2api.LANSaved {
			s, err := i.nearbySaved(kv)
			if err != nil {
				return v2api.LANSaved{Mode: "off"} // a choice that cannot be read opens nothing
			}
			return v2api.LANSaved{Mode: s.Mode, Networks: s.Networks}
		},
		Save: func(change func(mode *string, networks *[]string)) error {
			i.nearby.mu.Lock()
			defer i.nearby.mu.Unlock()
			s, err := i.nearbySaved(kv)
			if err != nil {
				return err
			}
			change(&s.Mode, &s.Networks)
			raw, err := json.Marshal(s)
			if err != nil {
				return err
			}
			return kv.Put([]byte(nearbyKey), raw)
		},
		RelayOnly: func() bool { return i.rt.RelayOnlyChosen() },
		Here: func() []string {
			if ifc, ok := i.nearbyNetwork(); ok {
				return []string{ifc.NetID}
			}
			return nil
		},
		State: func() (string, bool) {
			if f := i.nearby.feature; f != nil {
				return f.State().State, true
			}
			return "", false
		},
		Poke: i.pokeNearby,
		Peers: func() (out []string, ok bool) {
			for _, p := range i.app.NetStatus().Peers {
				out = append(out, p.Device)
			}
			return out, true
		},
		Sessions: func() []node.SessionStatus { return i.rt.Status().Sessions },
		Contacts: i.app.Contacts,
		Heard:    i.app.Heard,
		Devices: func(ctx context.Context, id node.NodeID) []node.DeviceID {
			ds, _ := i.rt.Devices(ctx, id)
			return ds
		},
		Emit: func(device string, on bool) {
			i.ev.emit(callEvent("lan.nearby", "lan:nearby", map[string]any{"device": device, "on": on}))
		},
	})
}

// startNearby starts the feature. A failure leaves it off: the messenger works without it.
func (i *instance) startNearby() {
	if i.cb == nil {
		return
	}
	opt := i.nearby.side.Options()
	opt.Transport = i.nearbyTransport()
	f, err := i.rt.StartLAN(opt)
	if err != nil {
		slog.Warn("nearby contacts are off", "err", err)
		return
	}
	i.nearby.feature = f
}

// nearbyTransport is the UDP transport over the network the host names, every socket bound to it by the host.
func (i *instance) nearbyTransport() lan.Transport {
	return &listening{Transport: lan.NetTransport{List: i.nearbyInterfaces, Control: i.bindNearby}, tell: i.cb.NearbyListening}
}

func (i *instance) bindNearby(fd uintptr) error { return i.cb.BindNearby(int(fd)) }

// listening tells the host when the first socket of the transport is open and when the last one is closed.
type listening struct {
	lan.Transport
	tell func(open bool)

	mu   sync.Mutex // also held while telling: the host hears the changes in their order
	open int
}

func (l *listening) Open(ifc lan.IfaceInfo) (lan.Conn, error) {
	conn, err := l.Transport.Open(ifc)
	if err != nil {
		return nil, err
	}
	l.count(1)
	return &listeningConn{Conn: conn, closed: sync.OnceFunc(func() { l.count(-1) })}, nil
}

func (l *listening) count(by int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	was := l.open
	l.open += by
	if (was == 0) != (l.open == 0) {
		l.tell(l.open > 0)
	}
}

type listeningConn struct {
	lan.Conn
	closed func()
}

func (c *listeningConn) Close() error {
	err := c.Conn.Close()
	c.closed()
	return err
}

// pokeNearby makes the feature look at the network and the settings now. It does not wait: a tick opens sockets
// and calls the host.
func (i *instance) pokeNearby() {
	if f := i.nearby.feature; f != nil {
		go f.Poke()
	}
}

func (i *instance) stopNearby() {
	if f := i.nearby.feature; f != nil {
		f.Stop()
	}
}
