package bootstrap_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// bootstrap-list.md section 3: a release key signs the list a release manifest carries (objects.md
// §9), and nothing else; the site and the build need a list key.
func TestReleaseKeySignsOnlyTheListOfAManifest(t *testing.T) {
	listKey, release := testSigner(t, 61), testSigner(t, 62)
	byRelease, err := bootstrap.SealList(release, 5, uint64(testNow.Add(time.Hour).Unix()), listB+"\n")
	if err != nil {
		t.Fatal(err)
	}
	cfg := bootstrap.ManagerConfig{
		Keys: []keys.AKey{listKey.Public()}, ReleaseKeys: []keys.AKey{release.Public()},
		KV: newMemKV(), Now: func() time.Time { return testNow },
	}
	m := bootstrap.OpenManager(cfg)
	if err := m.Offer(byRelease); !errors.Is(err, bootstrap.ErrListSignature) {
		t.Fatalf("a release key signed the list of the site: %v", err)
	}
	built := cfg
	built.Builtin, built.KV = byRelease, nil
	if bootstrap.OpenManager(built).Seq() != 0 {
		t.Fatal("a release key signed the list of the build")
	}
	if err := m.Check(byRelease); err != nil {
		t.Fatalf("the list of a manifest: %v", err)
	}
	path := filepath.Join(t.TempDir(), "update.bin")
	if err := os.WriteFile(path, byRelease, 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.OfferFile(path); !ok || err != nil {
		t.Fatalf("the update file of a manifest: %v %v", ok, err)
	}
	if got := bootstrap.OpenManager(cfg).Seq(); got != 5 {
		t.Fatalf("after a restart seq %d", got)
	}
}
