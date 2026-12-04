//go:build windows

package nativecap

import "testing"

// ECHOFOG_STREAM_LAYERS is the switch of the temporal layers of a stream (E30-ENC-RC-1). Without it
// the stream asks for what the frame rate gives, three at 60 fps; with it for that many at most.
func TestStreamLayersSwitch(t *testing.T) {
	for _, c := range []struct {
		env           string
		fps, opt, out int
	}{
		{"", 60, 0, 3},
		{"", 30, 0, 2},
		{"", 15, 0, 1},
		{"1", 60, 0, 1},
		{"2", 60, 0, 2},
		{"3", 30, 0, 2}, // never more than the frame rate carries
		{"2", 15, 0, 1},
		{"0", 60, 0, 3},
		{"4", 60, 0, 3},
		{"one", 60, 0, 3},
		{"1", 60, 3, 3}, // what the caller asks for in Options comes first
	} {
		t.Setenv("ECHOFOG_STREAM_LAYERS", c.env)
		s := &Stream{o: Options{TemporalLayers: c.opt}}
		if got := s.temporalLayers(c.fps); got != c.out {
			t.Errorf("ECHOFOG_STREAM_LAYERS=%q at %d fps, Options %d: %d layers, want %d", c.env, c.fps, c.opt, got, c.out)
		}
	}
}
