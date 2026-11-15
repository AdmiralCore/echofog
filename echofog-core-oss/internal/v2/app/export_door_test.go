package app

// DoorKnockTimedOutForTest runs what happens when a knock has waited its 30 s without an admit.
func DoorKnockTimedOutForTest(a *App, callID string) { a.knockTimedOut(callID) }
