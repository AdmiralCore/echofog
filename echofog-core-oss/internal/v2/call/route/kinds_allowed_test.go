package route

import (
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

type askedLink struct{ asked [][]mux.PathKind }

func (l *askedLink) PathKinds() map[mux.PathKind]int { return nil }
func (l *askedLink) MediaKinds(only ...mux.PathKind) map[mux.PathKind]int {
	l.asked = append(l.asked, slices.Clone(only))
	return map[mux.PathKind]int{mux.PathDirect: 1, mux.PathRelay: 1}
}
func (l *askedLink) SendDatagramVia(mux.PathKind, uint64, []byte) error { return nil }

// Sending asks the link about the kinds the route allows, and no others (review 789, finding 4).
func TestSendAsksAboutTheKindsTheRouteAllows(t *testing.T) {
	for _, tc := range []struct {
		r    Route
		want []mux.PathKind
	}{
		{Direct, []mux.PathKind{mux.PathDirect}},
		{Relay, []mux.PathKind{mux.PathRelay}},
		{Auto, []mux.PathKind{mux.PathDirect, mux.PathRelay}},
	} {
		l := &askedLink{}
		if _, err := Send(tc.r, l, 1, []byte("x")); err != nil {
			t.Fatalf("%v: %v", tc.r, err)
		}
		if len(l.asked) == 0 || !slices.Equal(l.asked[0], tc.want) {
			t.Fatalf("%v asked about %v, want %v", tc.r, l.asked, tc.want)
		}
	}
}
