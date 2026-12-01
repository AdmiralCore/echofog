package route

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

type mediaLink struct{ live, media map[mux.PathKind]int }

func (l *mediaLink) PathKinds() map[mux.PathKind]int                 { return l.live }
func (l *mediaLink) MediaKinds(...mux.PathKind) map[mux.PathKind]int { return l.media }
func (l *mediaLink) SendDatagramVia(kind mux.PathKind, _ uint64, _ []byte) error {
	if l.media[kind] == 0 {
		return mux.ErrNoPathKind
	}
	return nil
}

// A direct path that lives and may not carry media (unproven, or failing beside a healthy relay
// path) does not draw the media of a call.
func TestSendFollowsThePathsMediaMayGoOn(t *testing.T) {
	l := &mediaLink{live: map[mux.PathKind]int{mux.PathDirect: 1, mux.PathRelay: 1},
		media: map[mux.PathKind]int{mux.PathRelay: 1}}
	k, err := Send(Auto, l, 1, []byte("x"))
	if err != nil || k != mux.PathRelay {
		t.Fatalf("sent on %v, %v; want the relay path", k, err)
	}
	if got := Kinds(l, Auto); got[mux.PathDirect] != 0 || !OnlyRelayed(got) {
		t.Fatalf("kinds %v", got)
	}
}
