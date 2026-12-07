package mobile

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// The list a release build embeds is the phone's too: its entries are there at the first start.
func TestThePhoneHasTheEntryListOfTheBuild(t *testing.T) {
	s, err := keys.NewEd25519Signer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	line := "noise3://192.0.2.10:4430?mask=" + strings.Repeat("ab", 32)
	raw, err := bootstrap.SealList(s, 1, uint64(time.Now().Add(24*time.Hour).Unix()), line+"\n")
	if err != nil {
		t.Fatal(err)
	}
	list, trusted := officialList, bootstrap.ListKeys
	officialList, bootstrap.ListKeys = func() []byte { return raw }, []keys.AKey{s.Public()}
	t.Cleanup(func() { officialList, bootstrap.ListKeys = list, trusted })

	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	if es := cur.boot.Entries(); len(es) != 1 || es[0].Line != line {
		t.Fatalf("%d entries: %v", len(es), cur.boot.Err())
	}
}
