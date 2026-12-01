package reality2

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

func TestTCPCarrierIsNamed(t *testing.T) {
	c, s := newTCPRig(t).pair(t)
	wantCarrierNames(t, "reality2-tcp", c, s)
}
