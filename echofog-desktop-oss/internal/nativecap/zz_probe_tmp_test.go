//go:build windows

package nativecap

import "testing"

// Temporary probe, never committed: what the app's own code sees of the monitors.
func TestTmpProbeMonitors(t *testing.T) {
	for _, s := range Sources() {
		if s.Kind == "monitor" {
			t.Logf("MON %s %dx%d @%d primary=%v", s.ID, s.Width, s.Height, s.RefreshHz, s.Primary)
		}
	}
	for _, hz := range []int{59, 60, 75, 90, 100, 120, 144, 165, 170, 175, 180, 200, 240, 360} {
		t.Logf("HZ %d -> 120:%d 144:%d", hz, pickFPS(120, hz, nil), pickFPS(144, hz, nil))
	}
}
