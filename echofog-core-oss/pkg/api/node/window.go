package node

// windowAware is the part of the v2 app that cares whether the window is shown.
type windowAware interface{ SetWindowOpen(open bool) }

type windowTarget struct{ app windowAware }

// SetWindowOpen says whether the application's window is shown (protocol 2): while it is, the
// groups in which something is happening are checked against a member (services.md §11.2). Until
// the window says so it counts as closed.
func (n *NodeApi) SetWindowOpen(open bool) {
	if t := n.window.Load(); t != nil {
		t.app.SetWindowOpen(open)
	}
}
