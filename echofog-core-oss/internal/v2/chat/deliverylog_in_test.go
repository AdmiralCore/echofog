package chat

import (
	"encoding/hex"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestALetterThatComesInIsWrittenOnceAndItsConfirmationToo(t *testing.T) {
	w := newWorld(t)
	out := &lines{}
	w.tune = func(sc *ServiceConfig) { sc.Log = slog.New(slog.NewTextHandler(out, nil)) }
	a, b := w.newPeer(), w.newPeer()
	id := w.send(a, b, "hello there")
	w.pass(a, 5*time.Second)
	eventually(t, "the letter is confirmed", func() bool { return status(a, id) == StateDelivered })
	a.svc.Wait()
	b.svc.Wait()
	short := "msg=" + hex.EncodeToString(id[:4])
	var opened, confirming int
	for _, l := range strings.Split(out.String(), "\n") {
		if !strings.Contains(l, `msg="delivery: in"`) || !strings.Contains(l, short) {
			continue
		}
		if strings.Contains(l, "state=opened") && strings.Contains(l, "path=direct") {
			opened++
		}
		if strings.Contains(l, "state=confirming") {
			confirming++
		}
	}
	if opened != 1 || confirming != 1 {
		t.Fatalf("opened %d, confirming %d, want one of each; journal:\n%s", opened, confirming, out.String())
	}
}
