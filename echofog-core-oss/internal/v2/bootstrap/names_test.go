package bootstrap_test

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The name server is what the signed list in force says by a #names line: no card of it is needed
// in the list.
func TestNameServersOfTheSignedList(t *testing.T) {
	contact := vectorLink(t, "contact")
	es, err := bootstrap.Parse(contact+"\n", vectorTime)
	if err != nil {
		t.Fatal(err)
	}
	device, nodeID := es[0].Card.DeviceID, es[0].Card.NodeID
	s, names := testSigner(t, 7), testSigner(t, 9)
	line := "#names v=1 key=" + base64.RawURLEncoding.EncodeToString(names.Public()) +
		" device=" + base64.RawURLEncoding.EncodeToString(device[:]) +
		" node=" + base64.RawURLEncoding.EncodeToString(nodeID[:]) + " role=primary"
	open := func(text string) *bootstrap.Manager {
		raw, err := bootstrap.SealList(s, 12, uint64(vectorTime.Add(30*24*time.Hour).Unix()), text)
		if err != nil {
			t.Fatal(err)
		}
		return bootstrap.OpenManager(bootstrap.ManagerConfig{Builtin: raw, Keys: []keys.AKey{s.Public()},
			Now: func() time.Time { return vectorTime }})
	}

	lines := open(listA + "\n" + line + "\n").NameServers()
	if len(lines) != 1 || !lines[0].Primary || lines[0].Device != device || lines[0].Node != nodeID ||
		!names.Public().Equal(lines[0].Key) {
		t.Fatalf("lines %+v", lines)
	}
	if lines := open(listA + "\n").NameServers(); len(lines) != 0 {
		t.Fatalf("names without a line: %+v", lines)
	}
	// a relay is taken from the list by its node ID, and only when its card there says it relays
	card := es[0].Card
	relays := card.Body.GetFlags()&objects.FlagRelay != 0
	m := open(contact + "\n")
	if got := m.RelayCard(card.NodeID); (got != nil) != relays {
		t.Fatalf("a relay card of a node that relays: %v, got %v", relays, got != nil)
	}
	if m.RelayCard([32]byte{1}) != nil {
		t.Fatal("a card of a node the list does not name")
	}
}
