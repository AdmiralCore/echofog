package nativecap

import "testing"

func TestScalerWanted(t *testing.T) {
	for v, want := range map[string]scaleKind{"": scaleDriver, "bicubic": scaleBicubic, "area": scaleArea, "lanczos": scaleDriver, "0": scaleDriver} {
		got := scalerWanted(func(k string) string {
			if k != "ECHOFOG_SCALER" {
				t.Fatalf("read %q", k)
			}
			return v
		})
		if got != want {
			t.Errorf("ECHOFOG_SCALER=%q: %v, want %v", v, got, want)
		}
	}
}
