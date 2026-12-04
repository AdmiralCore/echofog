//go:build windows

package nativecap

import (
	"fmt"
	"maps"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// layerSwitch is a change of the temporal layers in a bench run, with or without a keyframe.
type layerSwitch struct {
	layers int
	key    bool
}

// parseLayerSwitches reads ECHOFOG_ENC_BENCH_SWITCH: frame:layers[k] with commas between, layers 0 to
// 3 (0: all the encoder was made with), k: that frame is asked to be a keyframe.
func parseLayerSwitches(s string) (map[int]layerSwitch, error) {
	out := map[int]layerSwitch{}
	if s == "" {
		return out, nil
	}
	for _, part := range strings.Split(s, ",") {
		at, to, ok := strings.Cut(part, ":")
		num, key := strings.CutSuffix(to, "k")
		frame, err1 := strconv.Atoi(at)
		layers, err2 := strconv.Atoi(num)
		if !ok || err1 != nil || err2 != nil || frame < 0 || layers < 0 || layers > 3 {
			return nil, fmt.Errorf("ECHOFOG_ENC_BENCH_SWITCH %q: frame:layers[k]", part)
		}
		out[frame] = layerSwitch{layers, key}
	}
	return out, nil
}

// switchingEncoder changes the layers of the encoder before the frames named.
type switchingEncoder struct {
	*nvEncoder
	n  int
	at map[int]layerSwitch
}

func (s *switchingEncoder) encode(tex unsafe.Pointer, pts time.Duration, keyframe bool) error {
	if c, ok := s.at[s.n]; ok {
		if !s.setLayers(c.layers) {
			return fmt.Errorf("frame %d: the encoder refused %d layers", s.n, c.layers)
		}
		keyframe = keyframe || c.key
	}
	s.n++
	return s.nvEncoder.encode(tex, pts, keyframe)
}

// withLayerSwitches is e with the changes of ECHOFOG_ENC_BENCH_SWITCH, if any.
func withLayerSwitches(e *nvEncoder) (frameEncoder, error) {
	at, err := parseLayerSwitches(os.Getenv("ECHOFOG_ENC_BENCH_SWITCH"))
	if err != nil || len(at) == 0 {
		return e, err
	}
	return &switchingEncoder{nvEncoder: e, at: at}, nil
}

func TestParseLayerSwitches(t *testing.T) {
	got, err := parseLayerSwitches("1:1,300:0k")
	if err != nil || !maps.Equal(got, map[int]layerSwitch{1: {1, false}, 300: {0, true}}) {
		t.Fatalf("%v, %v", got, err)
	}
	if got, err := parseLayerSwitches(""); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v, %v", got, err)
	}
	for _, bad := range []string{"x", "5", "5:4", "-1:1", "5:1x", "5:"} {
		if _, err := parseLayerSwitches(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
