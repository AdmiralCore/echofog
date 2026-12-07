package app

import "time"

// SetHistoryLimits shrinks the window and the batches for a test and lifts the rates (the clock of the tests
// stands still); it gives back the old values.
func SetHistoryLimits(events, batchBytes int) (restore func()) {
	oe, ob, ou, oa := histMaxEvents, histBatchBytes, histBurst, histAsks
	histMaxEvents, histBatchBytes, histBurst, histAsks = events, batchBytes, 16<<20, 1<<20
	return func() { histMaxEvents, histBatchBytes, histBurst, histAsks = oe, ob, ou, oa }
}

// SetHistoryBurst shrinks what a device hands out at once.
func SetHistoryBurst(n int) (restore func()) {
	o := histBurst
	histBurst = n
	return func() { histBurst = o }
}

// SetHistoryWindow changes how far back the history goes.
func SetHistoryWindow(d time.Duration) (restore func()) {
	o := histWindow
	histWindow = d
	return func() { histWindow = o }
}
