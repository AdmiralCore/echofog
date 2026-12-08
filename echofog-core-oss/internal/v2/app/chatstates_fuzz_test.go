package app_test

import (
	"encoding/hex"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
)

// Whatever the saved marks hold, the states load and answer.
func FuzzLoadChatStates(f *testing.F) {
	f.Add("sm/", "00000000000000000000000000000000", []byte{1, 2, 3})
	f.Add("sm/", "zz", make([]byte, 41))
	f.Add("sm/", "00000000000000000000000000000000", make([]byte, 41))
	f.Add("ds/", "e", []byte{})
	f.Add("ds/", "e", make([]byte, 8))
	f.Add("dr/", "e", []byte(nil))
	f.Fuzz(func(t *testing.T, prefix, name string, value []byte) {
		kv := newKV()
		if err := kv.Put([]byte(prefix+name), value); err != nil {
			t.Skip()
		}
		s := app.NewChatStatesKV(kv)
		s.Saved = func([16]byte) (chat.State, string, bool) { return chat.StateStale, "why", true }
		s.StateOf(name)
		if len(value) > 40 {
			s.StateOf(string(value[40:]))
		}
		if id, err := hex.DecodeString(name); err == nil && len(id) == 16 {
			s.OnStatus([16]byte(id), chat.StateDelivered)
		}
	})
}
