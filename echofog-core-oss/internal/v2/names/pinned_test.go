package names

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPinnedAsFindsTheContactOfAName(t *testing.T) {
	_, _, c := newClientWorld(t)
	node := [32]byte{5}
	require.NoError(t, c.Pin(node, Person{Name: "alice"}))
	got, m, ok := c.PinnedAs("alice")
	require.True(t, ok)
	assert.Equal(t, node, got)
	assert.Equal(t, "alice", m.Name)
	_, _, ok = c.PinnedAs("bob")
	assert.False(t, ok)
}

// The weekly check goes by when this node asked, not by what time the server says it checked.
func TestCheckKeepsWhenItWasAsked(t *testing.T) {
	w, _, c := newClientWorld(t)
	node := [32]byte{5}
	require.NoError(t, c.Pin(node, Person{Name: "nobody"}))
	assert.True(t, c.CheckDue(node))
	_, err := c.Check(context.Background(), node)
	require.NoError(t, err)
	assert.False(t, c.CheckDue(node))
	w.pass(8 * 24 * time.Hour)
	assert.True(t, c.CheckDue(node))
}
