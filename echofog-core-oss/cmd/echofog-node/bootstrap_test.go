package main

import "testing"

// BOOT-RM-1: without --bootstrap or ECHOFOG_BOOTSTRAP the node joins through no built-in node; an
// explicit list from the operator is still used as given.
func TestBootstrapOnlyFromTheOperator(t *testing.T) {
	t.Setenv("ECHOFOG_BOOTSTRAP", "")
	if got := parseRunFlags(nil).config().Network.BootstrapNodes; len(got) != 0 {
		t.Fatalf("no --bootstrap and no ECHOFOG_BOOTSTRAP: %d entries, want none", len(got))
	}
	const a, b = "seed1.example.org:443/aa", "203.0.113.5:443/bb"
	t.Setenv("ECHOFOG_BOOTSTRAP", a+" , "+b)
	if got := parseRunFlags(nil).config().Network.BootstrapNodes; len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("ECHOFOG_BOOTSTRAP gave %q", got)
	}
	if got := parseRunFlags([]string{"--bootstrap", b}).config().Network.BootstrapNodes; len(got) != 1 || got[0] != b {
		t.Fatalf("--bootstrap gave %q", got)
	}
}
