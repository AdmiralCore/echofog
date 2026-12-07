package chat

import (
	"testing"
	"time"
)

// Whatever a record of the outbox holds, the service starts, runs a pass and answers for its letters.
func FuzzStartWithADamagedLetter(f *testing.F) {
	for _, seed := range []string{
		``, `{`, `null`, `{}`, `[]`,
		`{"state":99,"next":-9223372036854775808,"attempts":-5,"seq":18446744073709551615}`,
		`{"state":0,"attempts":-1,"why":"x"}`,
		`{"state":0,"attempts":9223372036854775807,"until":1,"call":true}`,
		`{"state":1,"env":"AA==","posted":9223372036854775807,"gone":[[1]],"owed":[[2]],"owed_at":-1,"stale":true,"full":true}`,
		`{"state":0,"recovery":true,"env":"AA=="}`,
		`{"state":0,"plain":"AA==","init":true,"boxed":"AA=="}`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		w := newWorld(t)
		a, b := w.newPeer(), w.newPeer()
		w.down[b.self.Device] = true
		id := w.send(a, b, "kept")
		if err := a.svc.cfg.Store.Put(outKey(id), raw); err != nil {
			t.Skip()
		}
		a.restart()
		a.svc.RetryNow(nil)
		w.clock.Add(time.Minute)
		w.tick(a)
		a.svc.Wait()
		a.svc.Detail(id)
		a.svc.Detail([16]byte{})
	})
}
