package app

// SetHistoryLimits shrinks the window and the batches for a test and gives back the old values.
func SetHistoryLimits(events, batchBytes int) (restore func()) {
	oe, ob := histMaxEvents, histBatchBytes
	histMaxEvents, histBatchBytes = events, batchBytes
	return func() { histMaxEvents, histBatchBytes = oe, ob }
}
