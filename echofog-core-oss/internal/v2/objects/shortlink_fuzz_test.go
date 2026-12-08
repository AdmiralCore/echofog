package objects

import (
	"bytes"
	"testing"
)

// FuzzParseShortLink: a short link is typed or pasted by a person. What parses writes back to a
// link that parses to the same.
func FuzzParseShortLink(f *testing.F) {
	l := ShortLink{Account: [32]byte{1}, Anchor: [32]byte{2}, Token: [16]byte{3}, Sum: [8]byte{4}}
	f.Add(EncodeShortLink(l))
	l.Secret = bytes.Repeat([]byte{7}, accessSecretN)
	l.Node = "noise3://203.0.113.7:443?device=aaaa&mask=bbbb"
	f.Add(EncodeShortLink(l))
	f.Add(WebLink(DefaultJoinPage, EncodeShortLink(l)))
	f.Add("echofog://join?v=2&k=&p=&h=")
	f.Fuzz(func(t *testing.T, s string) {
		got, err := ParseShortLink(s)
		if err != nil {
			return
		}
		again, err := ParseShortLink(EncodeShortLink(*got))
		if err != nil {
			t.Fatalf("written back: %v", err)
		}
		if again.Account != got.Account || again.Anchor != got.Anchor || again.Token != got.Token || again.Sum != got.Sum ||
			again.Node != got.Node || !bytes.Equal(again.Secret, got.Secret) {
			t.Fatalf("%+v became %+v", got, again)
		}
	})
}
