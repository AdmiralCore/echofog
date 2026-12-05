//go:build windows

package nativecap

import "time"

// queryRefSupport asks the driver whether it can leave reference pictures out.
func (e *nvEncoder) queryRefSupport() bool { return false }

func (e *nvEncoder) refRecovery() bool { return false }

func (e *nvEncoder) invalidateRefs(after uint32, rtpOf func(time.Duration) uint32) bool { return false }

// RefRecovery reports whether the encoder in use can answer a viewer's ref_invalidate.
func (s *Stream) RefRecovery() bool { return false }

// InvalidateRefs has the next picture refer to none newer than the one with the RTP timestamp after.
func (s *Stream) InvalidateRefs(after uint32) bool { return false }
