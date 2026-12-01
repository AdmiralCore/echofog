//go:build !unix

package relay

import "time"

type systemProbe struct{}

func (systemProbe) CPU() (time.Duration, bool) { return 0, false }
