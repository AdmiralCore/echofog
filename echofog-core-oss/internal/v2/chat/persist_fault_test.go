package chat

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/store"
)

type refusingPut struct{ store.KV }

func (refusingPut) Put([]byte, []byte) error { return errors.New("the disk refused the write") }

// A message whose state stays in memory only is lost by a restart: the log says so.
func TestAMessageThatIsNotSavedIsLogged(t *testing.T) {
	log := &bytes.Buffer{}
	s := &Service{cfg: ServiceConfig{Store: refusingPut{}, Log: slog.New(slog.NewTextHandler(log, nil))}}
	s.persistOrLog(&item{ID: [16]byte{0xab}})
	for _, want := range []string{"not saved", "ab00", "refused the write"} {
		if !strings.Contains(log.String(), want) {
			t.Fatalf("log lacks %q: %q", want, log.String())
		}
	}
}
