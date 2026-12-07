package node

import "testing"

// The adapters software makes keep their addresses when the Wi-Fi is gone: they are not a network.
func TestOnlyRealAdaptersMakeANetwork(t *testing.T) {
	t.Parallel()
	hw := func(addr bool) adapter { return adapter{kind: adapterHardware, hasAddr: addr} }
	virtual := adapter{kind: adapterVirtual, hasAddr: true}
	ppp := adapter{kind: adapterPPP, hasAddr: true}
	unknown := adapter{kind: adapterUnknown, hasAddr: true}
	for _, tc := range []struct {
		name string
		list []adapter
		want bool
	}{
		{"nothing", nil, false},
		{"a desktop without a network, its hypervisor adapters up", []adapter{hw(false), hw(false), virtual, virtual}, false},
		{"a card with an address", []adapter{virtual, hw(true)}, true},
		{"PPPoE: the address is on the PPP link", []adapter{hw(false), virtual, ppp}, true},
		{"a container: no hardware adapter at all", []adapter{virtual}, true},
		{"a system that cannot say", []adapter{unknown}, true},
		{"a system that cannot say about one of them", []adapter{hw(false), unknown}, true},
	} {
		if got := networkAmong(tc.list); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
