package links_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// handed is an anchor that hands out whatever the input holds.
type handed []byte

func (h handed) PutLinkCard(context.Context, string, []byte) (a [32]byte, tk [16]byte, err error) {
	return a, tk, nil
}

func (h handed) GetLinkCard(context.Context, [32]byte, [16]byte, [8]byte) ([]byte, error) {
	return h, nil
}

type atTime time.Time

func (c atTime) Now() time.Time { return time.Time(c) }

// FuzzExpandBlob: what the anchor hands out for a short link whose sum fits it. Only a card of the
// account of the link becomes a long link.
func FuzzExpandBlob(f *testing.F) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "docs", "protocol", "v2", "vectors", "link.json"))
	if err != nil {
		f.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		f.Fatal(err)
	}
	now := time.Unix(1793664000, 0)
	var account [32]byte
	for _, which := range []string{"contact", "invitation"} {
		sub, _ := doc[which].(map[string]any)
		s, _ := sub["link"].(string)
		pl, err := objects.ParseLink(s)
		if err != nil {
			f.Fatal(err)
		}
		card, err := objects.VerifyCard(pl.Card, now)
		if err != nil {
			f.Fatal(err)
		}
		copy(account[:], card.Account.Key())
		f.Add([]byte(s), byte(0))
		f.Add([]byte(s), byte(1)) // the link is of another account than the card
	}
	f.Add([]byte("echofog://join?v=2&card=AAAA"), byte(0))
	f.Fuzz(func(t *testing.T, blob []byte, other byte) {
		want := account
		want[0] ^= other
		short := objects.ShortLink{Account: want}
		sum := sha256.Sum256(blob)
		copy(short.Sum[:], sum[:])
		svc, err := links.New(links.Config{Cards: nil, Clock: atTime(now), LinkCards: handed(blob)})
		if err != nil {
			t.Skip(err)
		}
		long, err := svc.Expand(context.Background(), objects.EncodeShortLink(short))
		if err != nil {
			return
		}
		pl, err := objects.ParseLink(long)
		if err != nil {
			t.Fatalf("the long link does not parse: %v", err)
		}
		card, err := objects.VerifyCard(pl.Card, now)
		if err != nil || string(card.Account.Key()) != string(want[:]) {
			t.Fatalf("a card of another account: %v", err)
		}
	})
}
