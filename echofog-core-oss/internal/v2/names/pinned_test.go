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

// names.md §8: a name that is released or hidden just loses the mark; "moved" is another key.
func TestAGoneNameIsNotShownAsMoved(t *testing.T) {
	w, _, c := newClientWorld(t)
	ctx := context.Background()
	node := [32]byte{5}
	require.NoError(t, c.Pin(node, Person{Name: "alice", Checked: w.now}))
	got, err := c.Check(ctx, node)
	require.NoError(t, err)
	require.Equal(t, CheckGone, got)
	m, _ := c.Mark(node)
	checked, moved := m.Shown()
	assert.False(t, moved)
	assert.True(t, checked.IsZero(), "no mark is shown")
}

// names.md §8: each contact is checked at a random time of its own, never all at once.
func TestWeeklyChecksAreSpread(t *testing.T) {
	w, _, c := newClientWorld(t)
	var nodes [][32]byte
	for i := byte(1); i <= 5; i++ {
		nodes = append(nodes, [32]byte{i})
		require.NoError(t, c.Pin(nodes[i-1], Person{Name: "name" + string(rune('a'+i))}))
	}
	due := func() (n int) {
		for _, node := range nodes {
			if c.CheckDue(node) {
				n++
			}
		}
		return n
	}
	assert.Zero(t, due(), "not at once after adding")
	w.pass(8 * 24 * time.Hour)
	assert.Zero(t, due(), "nor all at once after the app was off")
	// each comes at its own time within the day that follows
	first, last, seen := time.Time{}, time.Time{}, map[[32]byte]bool{}
	for step := time.Duration(0); step <= 24*time.Hour; step += 15 * time.Minute {
		for _, node := range nodes {
			if !seen[node] && c.CheckDue(node) {
				seen[node], last = true, w.now
				if first.IsZero() {
					first = w.now
				}
			}
		}
		w.pass(15 * time.Minute)
	}
	assert.Len(t, seen, 5)
	assert.Greater(t, last.Sub(first), 2*time.Hour, "not as a batch")

	_, err := c.Check(context.Background(), nodes[0])
	require.NoError(t, err)
	assert.False(t, c.CheckDue(nodes[0]))
}
