//go:build windows

package nativecap

// SetTemporalLayers asks the running encoder for n temporal layers.
func (s *Stream) SetTemporalLayers(n int) {}

func (s *Stream) applyLayers(e frameEncoder) {}

func (e *nvEncoder) layersConfig(n int) bool { return false }
