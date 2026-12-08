package app

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// The report says over what each session runs and how many run over each kind, and nothing about whom or where.
func TestTheReportNamesThePathKindsWithoutAddressesOrKeys(t *testing.T) {
	s := func(via, at string, d byte) node.SessionStatus {
		return node.SessionStatus{Via: via, Remote: netip.MustParseAddrPort(at), Device: node.DeviceID{d, 0xab, 0xcd}}
	}
	var b strings.Builder
	pathLines([]node.SessionStatus{s(node.ViaLAN, "192.168.7.20:4101", 1), s(node.ViaRelay, "203.0.113.9:443", 2), s(node.ViaDirect, "198.51.100.7:5000", 3)},
		func(f string, args ...any) { fmt.Fprintf(&b, f+"\n", args...) })
	want := "paths now: lan 1  direct 1  relay 1\nsession 1: LAN (own network)\nsession 2: relay\nsession 3: direct\n"
	if b.String() != want {
		t.Fatalf("got:\n%s", b.String())
	}
}

// A session that started through a relay and moved to the own network is not counted as a relayed one.
func TestTheSessionCountGoesByThePathInUse(t *testing.T) {
	if relayed(node.SessionStatus{Path: mux.PathRelay, Via: node.ViaLAN}) || !relayed(node.SessionStatus{Path: mux.PathDirect, Via: node.ViaRelay}) {
		t.Fatal("counted by the path of the start")
	}
}
