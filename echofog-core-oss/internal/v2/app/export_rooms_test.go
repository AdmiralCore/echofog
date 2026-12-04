package app

import (
	"context"
	"time"
)

func (a *App) RoomBeaconsForTest() { a.roomBeacons(context.Background()) }

func (a *App) RoomMailDueForTest() { a.roomMailDue() }

// SetRoomStoredForTest sets when the anchor is said to have stored the letters that come.
func SetRoomStoredForTest(f func(context.Context) (time.Time, bool)) (restore func()) {
	old := roomStored
	roomStored = f
	return func() { roomStored = old }
}
