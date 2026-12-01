package chat

import (
	"errors"
	"time"
)

const (
	DirectHedge = 300 * time.Millisecond
	CallAfter   = 10 * time.Second
)

var ErrNotConnected = errors.New("chat: no open session with the device")
