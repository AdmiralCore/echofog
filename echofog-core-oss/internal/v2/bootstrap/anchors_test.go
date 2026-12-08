package bootstrap_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

const anchorAddr = "noise3://192.0.2.10:4430?mask=" + hexM

func anchorLine(node int, op string, addrs int) string {
	return fmt.Sprintf("anchor %064x %064x %s 64500%s", node, node+1000, op, strings.Repeat(" "+anchorAddr, addrs))
}

func anchorsTerm() uint64 { return uint64(testNow.Add(30 * 24 * time.Hour).Unix()) }

func TestAnchorList(t *testing.T) {
	s := testSigner(t, 7)
	release := []keys.AKey{s.Public()}
	raw, err := bootstrap.SealAnchorList(s, 3, anchorsTerm(), "# ours\n"+anchorLine(1, "echofog", 4)+"\n"+anchorLine(2, strings.Repeat("a", 32), 1)+"\n")
	if err != nil {
		t.Fatal(err)
	}
	l, err := bootstrap.OpenAnchorList(raw, release, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if l.Seq != 3 || len(l.Anchors) != 2 {
		t.Fatalf("%+v", l)
	}
	a := l.Anchors[0]
	if a.Node[31] != 1 || a.Operator != "echofog" || a.ASN != 64500 || len(a.Addrs) != 4 || a.Addrs[0].Addr.GetPort() != 4430 {
		t.Fatalf("%+v", a)
	}
	// the two kinds of list do not read as each other: an older build keeps its list of entry nodes
	if _, err := bootstrap.OpenList(raw, release, testNow); !errors.Is(err, bootstrap.ErrList) {
		t.Fatalf("an anchor list read as a list of entry nodes: %v", err)
	}
	entry, err := bootstrap.SealList(s, 3, anchorsTerm(), listA+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bootstrap.OpenList(entry, release, testNow); err != nil {
		t.Fatalf("the old list: %v", err)
	}
	if _, err := bootstrap.OpenAnchorList(entry, release, testNow); !errors.Is(err, bootstrap.ErrList) {
		t.Fatalf("a list of entry nodes read as an anchor list: %v", err)
	}
	bad := bytes.Clone(raw)
	bad[listBodyAt()] ^= 1
	if _, err := bootstrap.OpenAnchorList(bad, release, testNow); !errors.Is(err, bootstrap.ErrListSignature) {
		t.Fatalf("forged: %v", err)
	}
	if _, err := bootstrap.OpenAnchorList(raw, []keys.AKey{testSigner(t, 8).Public()}, testNow); !errors.Is(err, bootstrap.ErrListSignature) {
		t.Fatalf("foreign key: %v", err)
	}
	if _, err := bootstrap.OpenAnchorList(raw, release, testNow.Add(31*24*time.Hour)); !errors.Is(err, bootstrap.ErrListExpired) {
		t.Fatalf("expired: %v", err)
	}
}

func TestAnchorListLimits(t *testing.T) {
	s := testSigner(t, 7)
	open := func(text string) error {
		raw, err := bootstrap.SealAnchorList(s, 1, anchorsTerm(), text)
		if err != nil {
			t.Fatal(err)
		}
		_, err = bootstrap.OpenAnchorList(raw, []keys.AKey{s.Public()}, testNow)
		return err
	}
	many := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(anchorLine(i+1, "o", 1) + "\n")
		}
		return b.String()
	}
	if err := open(many(bootstrap.MaxAnchorEntries)); err != nil {
		t.Fatalf("%d anchors: %v", bootstrap.MaxAnchorEntries, err)
	}
	for name, text := range map[string]string{
		"257 anchors":           many(bootstrap.MaxAnchorEntries + 1),
		"five addresses":        anchorLine(1, "o", 5),
		"no address":            anchorLine(1, "o", 0),
		"operator of 33 bytes":  anchorLine(1, strings.Repeat("a", 33), 1),
		"operator of capitals":  anchorLine(1, "Ours", 1),
		"the same node twice":   anchorLine(1, "o", 1) + "\n" + anchorLine(1, "p", 1),
		"short node":            strings.Replace(anchorLine(1, "o", 1), "anchor 0", "anchor ", 1),
		"bad provider":          strings.Replace(anchorLine(1, "o", 1), " 64500", " x", 1),
		"an entry line":         listA,
		"an address that names": anchorLine(1, "o", 0) + " " + listB,
	} {
		if err := open(text); !errors.Is(err, bootstrap.ErrList) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestReleaseKeyRotation(t *testing.T) {
	old, next := testSigner(t, 7), testSigner(t, 8)
	release := []keys.AKey{old.Public()}
	raw, err := bootstrap.SealRotation(old, next, 4)
	if err != nil {
		t.Fatal(err)
	}
	r, err := bootstrap.OpenRotation(raw, release)
	if err != nil || r.Seq != 4 || !r.Old.Equal(old.Public()) || !r.New.Equal(next.Public()) {
		t.Fatalf("%+v %v", r, err)
	}
	// each signature counts
	for name, at := range map[string]int{"of the old key": len(raw) - 100, "of the new key": len(raw) - 1, "the number": 13} {
		bad := bytes.Clone(raw)
		bad[at] ^= 1
		if _, err := bootstrap.OpenRotation(bad, release); err == nil {
			t.Errorf("%s changed and accepted", name)
		}
	}
	if _, err := bootstrap.OpenRotation(raw, []keys.AKey{next.Public()}); !errors.Is(err, bootstrap.ErrListSignature) {
		t.Fatalf("the old key is not a release key: %v", err)
	}
	for _, b := range [][]byte{raw[:len(raw)-1], append(bytes.Clone(raw), 0)} {
		if _, err := bootstrap.OpenRotation(b, release); !errors.Is(err, bootstrap.ErrList) {
			t.Fatalf("%d bytes: %v", len(b), err)
		}
	}
	if _, err := bootstrap.SealRotation(old, old, 4); err == nil {
		t.Fatal("a rotation to itself")
	}
	if _, err := bootstrap.SealRotation(old, next, 0); err == nil {
		t.Fatal("seq 0")
	}
}
