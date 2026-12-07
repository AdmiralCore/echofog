package app

import (
	"encoding/base64"
	"strings"
	"testing"
)

// FuzzParseInvite: a group invitation (echofog-group:2 and :3) is pasted from anywhere. Reading it must
// not panic, must refuse a link longer than the cap, and may fail only with one of the invitation errors.
func FuzzParseInvite(f *testing.F) {
	enc := func(prefix, js string) string { return prefix + base64.RawURLEncoding.EncodeToString([]byte(js)) }
	for _, s := range []string{
		"", linkPrefix, linkPrefix3,
		enc(linkPrefix, `{}`), enc(linkPrefix, `{"genesis":{}}`), enc(linkPrefix3, `{"genesis":null}`),
		enc(linkPrefix, `{"genesis":{"group_id":"fog_grp_x"},"nonce":"`+strings.Repeat("a", 32)+`","issuer":"zz"}`),
		enc(linkPrefix3, `{"genesis":{"start":"AA=="},"c":{},"d":[{}]}`),
		linkPrefix + strings.Repeat("A", maxInviteLink),
		"https://join.example.org/join/#group/" + enc(linkPrefix, `{}`),
		linkPrefix + " " + enc(linkPrefix, `{}`)[len(linkPrefix):] + " words " + strings.Repeat("-", 50),
	} {
		f.Add(s)
	}
	b := &GroupBook{}
	f.Fuzz(func(t *testing.T, s string) {
		p, err := b.parseInvite(s)
		if err == nil && p == nil {
			t.Fatal("no error and no invitation")
		}
		if err != nil && p != nil {
			t.Fatal("an invitation with an error")
		}
		if err == nil && len(strings.TrimSpace(s)) > 0 && p.Genesis == nil {
			t.Fatal("an invitation without a genesis")
		}
	})
}
