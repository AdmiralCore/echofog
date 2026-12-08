package ws2

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

func wantCarrierNames(t *testing.T, name string, ends ...mux.Carrier) {
	t.Helper()
	for _, c := range ends {
		if got := mux.CarrierNameOf(c); got != name {
			t.Fatalf("carrier named %q, want %q", got, name)
		}
	}
}

// ws2 rides the code of reality2-tcp, and is not it.
func TestCarrierIsNamed(t *testing.T) {
	c, s := newRig(t).pair(t)
	wantCarrierNames(t, "ws2", c, s)
}
