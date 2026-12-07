package mailbox

import "testing"

// Whatever a queue record holds, the relay starts: the migration of owners skips what is damaged.
func FuzzStartWithADamagedQueueRecord(f *testing.F) {
	noKey := make([]byte, queueRecordSize)
	noKey[0] = queueRecordVersionOpen
	noKeyOld := make([]byte, queueRecordLegacySize)
	noKeyOld[0] = queueRecordVersionLegacy
	f.Add(noKey)
	f.Add(noKeyOld)
	f.Add([]byte{queueRecordVersionOpen, 1, 2})
	f.Add([]byte{})
	cfg, _, create := ownerWorld(f) // one store: a new one per input stalls the fuzzer
	f.Fuzz(func(t *testing.T, raw []byte) {
		if err := cfg.Store.Put(queueKey(create.Queue), raw); err != nil {
			t.Skip()
		}
		if _, err := New(cfg); err != nil {
			t.Fatal(err)
		}
	})
}
