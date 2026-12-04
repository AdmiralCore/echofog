//go:build windows

package nativecap

import (
	"maps"
	"testing"
)

// layerSwitch is a change of the temporal layers in a bench run, with or without a keyframe.
type layerSwitch struct {
	layers int
	key    bool
}

// parseLayerSwitches reads ECHOFOG_ENC_BENCH_SWITCH.
func parseLayerSwitches(s string) (map[int]layerSwitch, error) { return nil, nil }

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
