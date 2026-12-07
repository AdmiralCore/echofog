package app

import (
	"encoding/json"
	"testing"
)

// FuzzOpenAccount: a copy of the account (.fogacc) comes from anywhere. Opening it with a password must not panic, and
// nothing but the sealed content opens. FuzzAccountCopyDoc does the same for the plain copy that a device link carries.
func FuzzOpenAccount(f *testing.F) {
	sealed, err := sealAccount(&accountDoc{V: accVersion, Account: "aa"}, "long enough pass")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(sealed)
	f.Add(sealed[:len(sealed)-1])
	f.Add(append(append([]byte{}, sealed...), 0))
	f.Add([]byte(accMagic))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, in []byte) {
		if len(in) > 4096 {
			return
		}
		d, err := openAccount(in, "long enough pass")
		// the salt and the nonce differ in every fuzz process, so the content is compared, not the bytes
		if err == nil && (d.Account != "aa" || d.V != accVersion || len(d.Contact)+len(d.Spaces) != 0) {
			t.Fatalf("a made-up copy opened: %+v", d)
		}
	})
}

func FuzzAccountCopyDoc(f *testing.F) {
	f.Add([]byte(`{"v":1,"account":"aa","at":1,"contacts":[{}],"spaces":[{}]}`))
	f.Add([]byte(`{"v":1,"spaces":null}`))
	f.Add([]byte(`[`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		var doc accountDoc
		if len(raw) > accMaxPlain || json.Unmarshal(raw, &doc) != nil {
			return
		}
		if _, err := json.Marshal(&doc); err != nil {
			t.Fatal(err)
		}
	})
}
