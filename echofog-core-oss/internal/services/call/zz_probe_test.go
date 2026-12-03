package call

import (
	"fmt"
	"testing"
)

func TestZZ(t *testing.T) {
	rig := newSimRig(t)
	for seed := int64(1); seed <= 20; seed++ {
		r := runSim(rig, simStandQueueFree(seed))
		out := fmt.Sprintf("%2d rec %.1f: ", seed, r.RecoverRateS)
		for i := range r.Rates {
			if r.RateT[i] > 33 && r.RateT[i] < 41 {
				out += fmt.Sprintf("%.1f:%.0f ", r.RateT[i], r.Rates[i])
			}
		}
		fmt.Println(out)
	}
}
