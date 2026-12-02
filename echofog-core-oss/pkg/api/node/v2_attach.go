package node

import "github.com/echofog/echofog-core/pkg/api/v2api"

// AttachV2 gives the facade the v2 app layer: the network, access and contacts domains answer from
// it from now on. Call it once, before the UI reads the facade. At protocol 1 it does nothing.
func (n *NodeApi) AttachV2(a v2App) {
	if a == nil || n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return
	}
	nb := v2api.NewNetBackend(v2api.NetConfig{App: a, Entries: v2DesktopEntries{n}, Link: n.v2LinkState, Check: n.v2CheckMode, Restart: n.restartV2})
	n.backends.net = &v2DesktopNet{v2NetBackend: nb, api: n} // the proxy and anonymity settings are the desktop's
	n.lan.net.Store(nb)
	n.backends.contact = v2api.NewContactBackend(a)
	n.v2n.Attach(a)
	if w, ok := a.(windowAware); ok {
		n.window.Store(&windowTarget{w})
	}
}
