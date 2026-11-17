package routepolicy

import "testing"

func TestSplitHello(t *testing.T) {
	cases := []struct {
		mode   HelloSplitMode
		frozen bool
		want   bool
	}{
		{HelloSplitOff, false, false},
		{HelloSplitOff, true, false}, // the default is off even on a frozen network
		{HelloSplitAuto, false, false},
		{HelloSplitAuto, true, true},
		{HelloSplitOn, false, true},
		{HelloSplitOn, true, true},
		{HelloSplitMode(9), true, false}, // an unknown mode is off
	}
	for _, c := range cases {
		if got := SplitHello(c.mode, c.frozen); got != c.want {
			t.Errorf("SplitHello(%d, frozen=%v) = %v, want %v", c.mode, c.frozen, got, c.want)
		}
	}
}
