// Package retry is how work that failed is tried again without many tries landing at one instant.
package retry

import "time"

// ReturnSpread is the most the first try after the network came back is put off by.
const ReturnSpread = 2 * time.Second

// Backoff is the pause after the n-th failure in a row (n from 0): a uniform draw from the upper
// bound base·2ⁿ, which grows no further than ceil ("full jitter").
func Backoff(base, ceil time.Duration, n int) time.Duration { return 0 }

// Spread is a uniform draw from [0, most).
func Spread(most time.Duration) time.Duration { return 0 }
