package media

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// CALL-RELAY-2a. At a few hundred kbit/s two windows hold some tens of units, and three late ones
// are "ten percent": the grade that cuts a quarter of the rate, or half of it. A share is heavy
// only with enough units behind it.
func TestCongestion_AHeavyShareNeedsEnoughLostUnits(t *testing.T) {
	grade := func(lost, units float64, q int) Congestion {
		return CongestionOf(lost/units, lost/units, units, true, q, q)
	}
	assert.Less(t, grade(3, 30, 0), PathHeavy, "3 of 30")
	assert.Less(t, grade(6, 55, 0), PathHeavy, "6 of 55: the live case at about 1 Mbit/s")
	assert.Less(t, CongestionOf(7.0/28, 0, 30, true, 0, 0), PathHeavy, "7 of 28, a quarter")
	assert.Equal(t, PathMild, grade(6, 55, 0), "it is still some trouble")

	assert.Equal(t, PathHeavy, grade(8, 60, 0), "8 of 60")
	assert.Equal(t, PathHeavy, grade(30, 300, 0), "10 % of a fast stream, as before")
	assert.Equal(t, PathFlood, grade(12, 40, 0), "12 of 40")
	assert.Equal(t, PathFlood, grade(80, 300, 0), "as before")

	// the delay grades as before, however few the units
	assert.Equal(t, PathHeavy, grade(1, 30, 200))
	assert.Equal(t, PathFlood, grade(1, 30, 500))
}
