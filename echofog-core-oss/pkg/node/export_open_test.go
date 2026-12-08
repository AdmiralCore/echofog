package node

import (
	"sync/atomic"
	"testing"
)

// CountOpenings counts the openings of a node's database from here to the end of the test.
func CountOpenings(t *testing.T) *atomic.Int32 { return countOpenings(t) }
