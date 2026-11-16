package app

// DoorFlushKnockForTest ends the window in which a knocker collects challenges: the knock goes out now.
func DoorFlushKnockForTest(a *App, callID string) { a.sendKnock(callID) }

// DoorKnockTimedOutForTest runs what happens when a knock has waited its 30 s without an admit.
func DoorKnockTimedOutForTest(a *App, callID string) { a.knockTimedOut(callID) }
