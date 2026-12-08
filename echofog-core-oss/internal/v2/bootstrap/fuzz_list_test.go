package bootstrap_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// FuzzSignedList: the signed list of entry nodes and of anchors comes from a file or the site. The
// envelope takes any bytes; any text under a good signature gives a bounded list or an error.
func FuzzSignedList(f *testing.F) {
	s, err := keys.NewEd25519Signer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		f.Fatal(err)
	}
	trusted := []keys.AKey{s.Public()}
	term := uint64(testNow.Add(30 * 24 * time.Hour).Unix())
	for _, text := range []string{
		listA + "\n" + listB + "\n",
		"# c\n#names v=1 key=AA device=AA role=primary\n" + vectorLink(f, "contact") + "\n",
		"echofog://join?v=2&card=AAAA\n",
	} {
		raw, err := bootstrap.SealList(s, 1, term, text)
		if err != nil {
			f.Fatal(err)
		}
		anchors, err := bootstrap.SealAnchorList(s, 1, term, text)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(raw, text)
		f.Add(anchors, text)
	}
	f.Fuzz(func(t *testing.T, raw []byte, text string) {
		_, _ = bootstrap.OpenList(raw, trusted, testNow)
		_, _ = bootstrap.OpenAnchorList(raw, trusted, testNow)
		if signed, err := bootstrap.SealList(s, 1, term, text); err == nil {
			l, err := bootstrap.OpenList(signed, trusted, testNow)
			if err == nil && len(l.Entries) > bootstrap.MaxEntries {
				t.Fatalf("%d entries", len(l.Entries))
			}
		}
		if signed, err := bootstrap.SealAnchorList(s, 1, term, text); err == nil {
			_, _ = bootstrap.OpenAnchorList(signed, trusted, testNow)
		}
	})
}
