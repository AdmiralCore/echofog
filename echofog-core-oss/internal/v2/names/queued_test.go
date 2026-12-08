package names

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOnlyTheServersWordEndsAQueuedClaim(t *testing.T) {
	var none *Queued
	q := none.heard("alice", true, "queued")
	assert.Equal(t, &Queued{Name: "alice", Findable: true, Confirmed: true}, q)
	for _, status := range []string{"taken", "reserved", "bad-name", "too-soon", "invalid", "rate", "puzzle", "stale",
		"unavailable", "no-relay", "too-hard"} {
		assert.Equal(t, q, q.heard("bobby", true, status), status)
	}
	assert.Nil(t, q.heard("bobby", true, "ok"), "a claim the server takes replaces the waiting one")
	assert.Equal(t, "bobby", q.heard("bobby", true, "queued").Name)
	// sent and unanswered: it may be there
	assert.Equal(t, &Queued{Name: "alice"}, none.heard("alice", false, "unavailable"))
	assert.Nil(t, none.heard("alice", false, "no-relay"), "nothing left the node")
}
