//go:build windows

package nativecap

import (
	"slices"
	"testing"
)

// layerStub is an encoder whose temporal layers can be set while it runs.
type layerStub struct {
	stubEncoder
	asked []int
	live  int
}

func (s *layerStub) setLayers(n int) bool {
	s.asked = append(s.asked, n)
	if n == 0 {
		n = 3
	}
	s.live = n
	return true
}

func (s *layerStub) layerCount() int { return s.live }

// The call sets the layers of the running encoder, and an encoder made later (a change of level)
// starts with them (E30-LAYERS-1V1-1).
func TestStreamSetTemporalLayers(t *testing.T) {
	s := &Stream{}
	first := &layerStub{live: 3}
	s.enc.Store(&encRef{first})
	s.SetTemporalLayers(1)
	s.SetTemporalLayers(0)
	s.SetTemporalLayers(1)
	if !slices.Equal(first.asked, []int{1, 0, 1}) {
		t.Fatalf("asked %v", first.asked)
	}
	if got := s.Stats().TemporalLayers; got != 1 {
		t.Fatalf("stats say %d layers, want 1", got)
	}
	next := &layerStub{live: 3}
	s.applyLayers(next)
	if !slices.Equal(next.asked, []int{1}) {
		t.Fatalf("the next encoder was asked %v, want [1]", next.asked)
	}
	s.SetTemporalLayers(0)
	plain := &layerStub{live: 3}
	s.applyLayers(plain)
	if len(plain.asked) != 0 {
		t.Fatalf("with all layers wanted the next encoder is left alone, asked %v", plain.asked)
	}
	// an encoder that cannot change its layers is left as it is
	s.enc.Store(&encRef{&stubEncoder{}})
	s.SetTemporalLayers(1)
}

// The configuration of an encoder made with three layers takes another count; temporal SVC stays on
// (without its flag the stream breaks, see the probe).
func TestLayersConfig(t *testing.T) {
	hdr := off_NV_ENC_CONFIG_encodeCodecConfig
	e := newCfgOnly()
	e.layers = e.configure(3, 8000)
	for _, c := range []struct{ ask, want int }{{1, 1}, {0, 3}, {2, 2}, {7, 3}} {
		if !e.layersConfig(c.ask) {
			t.Fatalf("%d: refused", c.ask)
		}
		if got := e.cfg.get32(hdr + off_NV_ENC_CONFIG_H264_numTemporalLayers); got != uint32(c.want) {
			t.Fatalf("%d: numTemporalLayers %d, want %d", c.ask, got, c.want)
		}
		if e.cfg.get32(hdr)&bits_H264_enableTemporalSVC == 0 {
			t.Fatalf("%d: temporal SVC went off", c.ask)
		}
	}
	one := newCfgOnly()
	one.layers = one.configure(1, 8000)
	if one.layersConfig(1) {
		t.Fatal("an encoder made with one layer has nothing to change")
	}
}
