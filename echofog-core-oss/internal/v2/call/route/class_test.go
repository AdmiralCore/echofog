package route

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

type classLink struct {
	kinds map[mux.PathKind]int
	class mux.Class
	plain int
}

func (l *classLink) PathKinds() map[mux.PathKind]int { return l.kinds }
func (l *classLink) SendDatagramVia(mux.PathKind, uint64, []byte) error {
	l.plain++
	return nil
}
func (l *classLink) SendDatagramViaClass(_ mux.PathKind, c mux.Class, _ uint64, _ []byte) error {
	l.class = c
	return nil
}

type plainLink struct {
	kinds map[mux.PathKind]int
	sent  int
}

func (l *plainLink) PathKinds() map[mux.PathKind]int { return l.kinds }
func (l *plainLink) SendDatagramVia(mux.PathKind, uint64, []byte) error {
	l.sent++
	return nil
}

// A link that takes a class gets the class of the datagram; one that does not gets a plain send.
func TestSendClassGivesTheClassToALinkThatTakesIt(t *testing.T) {
	kinds := map[mux.PathKind]int{mux.PathRelay: 1}
	cl := &classLink{kinds: kinds}
	if _, err := SendClass(Auto, cl, mux.ClassAudio, 1, nil); err != nil || cl.class != mux.ClassAudio || cl.plain != 0 {
		t.Fatalf("class %v plain %d err %v", cl.class, cl.plain, err)
	}
	pl := &plainLink{kinds: kinds}
	if _, err := SendClass(Auto, pl, mux.ClassUpper, 1, nil); err != nil || pl.sent != 1 {
		t.Fatalf("a link without classes: sent %d err %v", pl.sent, err)
	}
}
