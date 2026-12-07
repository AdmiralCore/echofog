package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
)

func anchorSigner(t *testing.T, seed byte) *keys.Signer {
	t.Helper()
	s, err := keys.NewEd25519Signer(bytes.Repeat([]byte{seed}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func anchorListFile(t *testing.T, dir, name string, s *keys.Signer, seq uint64, nodes ...int) string {
	t.Helper()
	var sb strings.Builder
	for _, n := range nodes {
		fmt.Fprintf(&sb, "anchor %064x %064x pilot 64500 noise3://192.0.2.10:4430?mask=%s\n", n, n+1000, strings.Repeat("02", 32))
	}
	raw, err := bootstrap.SealAnchorList(s, seq, uint64(time.Now().Add(24*time.Hour).Unix()), sb.String())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// appliedAnchors opens the profile the way `efv2 run` does, with the list file of its settings, and
// reads the list the node holds afterwards.
func appliedAnchors(t *testing.T, dir, listPath string) (seq uint64, anchors int) {
	t.Helper()
	nf, err := loadNodeFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	nf.AnchorList = listPath
	if err := saveNodeFile(dir, nf); err != nil {
		t.Fatal(err)
	}
	a, err := openApp(context.Background(), dir, nil, nil)
	if err != nil {
		t.Fatalf("openApp: %v", err)
	}
	defer a.Close(context.Background())
	raw, err := a.store.Store(node.AnchorNamespace).Get([]byte("list"))
	if err != nil {
		return 0, 0
	}
	var held struct {
		Seq     uint64
		Anchors []json.RawMessage
	}
	if err := json.Unmarshal(raw, &held); err != nil {
		t.Fatal(err)
	}
	return held.Seq, len(held.Anchors)
}

// The list of the settings reaches the node when it is signed by a release key and newer than the one
// in force; every other list leaves the one in force as it was.
func TestAnchorListOfTheSettingsReachesTheNode(t *testing.T) {
	release, foreign := anchorSigner(t, 7), anchorSigner(t, 8)
	saved := bootstrap.ReleaseKeys
	bootstrap.ReleaseKeys = []keys.AKey{release.Public()}
	t.Cleanup(func() { bootstrap.ReleaseKeys = saved })

	dir := t.TempDir()
	if _, err := createIdentity(dir, "desktop"); err != nil {
		t.Fatal(err)
	}
	lists := t.TempDir()
	if seq, n := appliedAnchors(t, dir, anchorListFile(t, lists, "a5.bin", release, 5, 1, 2)); seq != 5 || n != 2 {
		t.Fatalf("a signed list: seq %d, %d anchors, want 5 and 2", seq, n)
	}
	tampered := anchorListFile(t, lists, "t9.bin", release, 9, 3)
	raw, err := os.ReadFile(tampered)
	if err != nil {
		t.Fatal(err)
	}
	// one letter of the operator name: the list still reads, only the signature tells
	raw[bytes.Index(raw, []byte("pilot"))+4] = 'u'
	if err := os.WriteFile(tampered, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"a foreign key":  anchorListFile(t, lists, "f9.bin", foreign, 9, 3),
		"a changed body": tampered,
		"an older seq":   anchorListFile(t, lists, "o3.bin", release, 3, 4),
		"the same seq":   anchorListFile(t, lists, "s5.bin", release, 5, 4),
		"a missing file": filepath.Join(lists, "none.bin"),
	} {
		if seq, n := appliedAnchors(t, dir, path); seq != 5 || n != 2 {
			t.Errorf("%s: the node holds seq %d with %d anchors, want 5 and 2", name, seq, n)
		}
	}
	if seq, n := appliedAnchors(t, dir, anchorListFile(t, lists, "a6.bin", release, 6, 1, 2, 3)); seq != 6 || n != 3 {
		t.Fatalf("a newer list: seq %d, %d anchors, want 6 and 3", seq, n)
	}
}

func TestLoadAnchorList(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.bin")
	if err := os.WriteFile(good, []byte("EFAL2\x00x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, err := loadAnchorList(good); err != nil || len(raw) == 0 {
		t.Fatalf("a file: %d bytes, %v", len(raw), err)
	}
	huge := filepath.Join(dir, "huge.bin")
	if err := os.WriteFile(huge, bytes.Repeat([]byte{1}, bootstrap.ListMaxBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadAnchorList(huge); err == nil {
		t.Error("a file over the limit was read")
	}
	if _, err := loadAnchorList(filepath.Join(dir, "none")); err == nil {
		t.Error("a missing file was read")
	}
}
