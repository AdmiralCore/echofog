package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

func decodeLink(t *testing.T, link, prefix string) map[string]any {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(link, prefix))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func encodeLinkMap(t *testing.T, m map[string]any, prefix string) string {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw)
}

// A node with a listener writes echofog-group:2 as before. A :3 link signs c and d: none of them
// can be changed, and a :2 link takes neither. When the link does not fit, d goes first.
func TestReachSpaceLinkFormat(t *testing.T) {
	_, ns, id := team(t, 2)
	alice := ns[0]
	inv, err := alice.app.GroupInviteCreate(context.Background(), id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(inv.Link, "echofog-group:2:") {
		t.Fatalf("a node with a listener writes %.20s", inv.Link)
	}
	if way, d, err := alice.app.ParseInviteForTest(inv.Link); err != nil || way || d != 0 {
		t.Fatalf(":2: %v %d %v", way, d, err)
	}
	// c and d injected into a :2 link are not taken
	m := decodeLink(t, inv.Link, "echofog-group:2:")
	m["d"] = []string{strings.Repeat("ab", 32)}
	m["c"] = map[string]any{"card": []byte("card"), "s": bytes.Repeat([]byte{1}, 16)}
	if way, d, err := alice.app.ParseInviteForTest(encodeLinkMap(t, m, "echofog-group:2:")); err != nil || way || d != 0 {
		t.Fatalf(":2 with c and d: %v %d %v", way, d, err)
	}

	deciders := []string{strings.Repeat("ab", 32), strings.Repeat("cd", 32)}
	card, secret := bytes.Repeat([]byte{7}, 500), bytes.Repeat([]byte{8}, 16)
	three, err := alice.app.RecodeInviteForTest(inv.Link, card, secret, deciders)
	if err != nil {
		t.Fatal(err)
	}
	if way, d, err := alice.app.ParseInviteForTest(three); !strings.HasPrefix(three, "echofog-group:3:") || err != nil || !way || d != 2 {
		t.Fatalf(":3: %v %d %v", way, d, err)
	}
	for name, change := range map[string]func(map[string]any){
		"another card": func(m map[string]any) { m["c"] = map[string]any{"card": []byte("other"), "s": secret} },
		"another secret": func(m map[string]any) {
			m["c"] = map[string]any{"card": card, "s": bytes.Repeat([]byte{9}, 16)}
		},
		"no way":         func(m map[string]any) { delete(m, "c") },
		"another d":      func(m map[string]any) { m["d"] = deciders[:1] },
		"a longer term":  func(m map[string]any) { m["e"] = m["e"].(float64) + 1000 },
		"approval taken": func(m map[string]any) { m["a"] = true },
	} {
		m := decodeLink(t, three, "echofog-group:3:")
		change(m)
		if _, _, err := alice.app.ParseInviteForTest(encodeLinkMap(t, m, "echofog-group:3:")); err == nil {
			t.Errorf("%s: a changed :3 link is accepted", name)
		}
	}
	// a :3 link read as :2 does not verify
	if _, _, err := alice.app.ParseInviteForTest("echofog-group:2:" + strings.TrimPrefix(three, "echofog-group:3:")); err == nil {
		t.Error("a :3 link passes as :2")
	}
	// more than four deciders are not taken
	five := []string{deciders[0], deciders[1], deciders[0], deciders[1], deciders[0]}
	if long, err := alice.app.RecodeInviteForTest(inv.Link, card, secret, five); err == nil {
		if _, _, err := alice.app.ParseInviteForTest(long); err == nil {
			t.Error("five deciders are accepted")
		}
	}
	// too long: d goes first, then the link is refused
	big := bytes.Repeat([]byte{7}, 1024)
	four := []string{deciders[0], deciders[1], deciders[0], deciders[1]}
	got, err := alice.app.RecodeInviteForTest(inv.Link, bytes.Repeat([]byte{7}, 1800), secret, four)
	if err == nil {
		if _, d, perr := alice.app.ParseInviteForTest(got); perr == nil && d != 0 {
			t.Errorf("d did not go first: %d keys, %d bytes", d, len(got))
		}
	}
	if _, err := alice.app.RecodeInviteForTest(inv.Link, bytes.Repeat(big, 3), secret, nil); err == nil {
		t.Error("a link over 4096 bytes is made")
	}
}
