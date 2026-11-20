package config

import "testing"

// BOOT-RM-1: a build carries no entry node addresses. A fresh profile joins the network only
// through a link or an invitation the person pastes, or an entry the operator sets explicitly.
func TestDefaultConfigCarriesNoBootstrapNodes(t *testing.T) {
	old := SeedNodes
	t.Cleanup(func() { SeedNodes = old })
	SeedNodes = ""

	if len(DefaultBootstrapNodes) != 0 {
		t.Fatalf("DefaultBootstrapNodes has %d built-in entries, want none", len(DefaultBootstrapNodes))
	}
	if got := DefaultConfig("").Network.BootstrapNodes; len(got) != 0 {
		t.Fatalf("a fresh profile dials %d built-in nodes, want none", len(got))
	}
}
