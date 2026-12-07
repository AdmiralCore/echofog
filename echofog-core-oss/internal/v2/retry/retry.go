// Package retry is how work that failed is tried again without many tries landing at one instant.
package retry

import (
	"math/rand/v2"
	"time"
)

// ReturnSpread is the most the first try after the network came back is put off by.
const ReturnSpread = 2 * time.Second

// Backoff is the pause after the n-th failure in a row (n from 0): a uniform draw from the upper
// bound base·2ⁿ, which grows no further than ceil ("full jitter").
func Backoff(base, ceil time.Duration, n int) time.Duration {
	upper := base
	for i := 0; i < n && upper < ceil; i++ {
		upper *= 2
	}
	return Spread(min(upper, ceil) + 1)
}

// Spread is a uniform draw from [0, most).
func Spread(most time.Duration) time.Duration {
	if most <= 0 {
		return 0
	}
	return rand.N(most)
}

// Jitter draws a fixed pause apart: between half of it and the whole of it, never longer.
func Jitter(d time.Duration) time.Duration {
	if d <= 1 {
		return d
	}
	return d/2 + Spread(d-d/2+1)
}
