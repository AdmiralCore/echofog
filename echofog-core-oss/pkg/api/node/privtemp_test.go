package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/pkg/node"
	"github.com/stretchr/testify/require"
)

// SEC-REST-1: clips and booth pictures are not left in the shared temporary folder of the system; they live in the
// profile's folder and go when the node stops and when it starts again (after a crash).

func privTempAPI(t *testing.T) (*NodeApi, string) {
	root := t.TempDir()
	cfg := config.DefaultConfig("t")
	cfg.Storage.DatabasePath = filepath.Join(root, "db")
	return NewNodeApi(node.NewNode(t.Context(), cfg, "t")), root
}

func inside(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
}

func TestBoothAndClipFoldersAreInsideTheProfile(t *testing.T) {
	api, root := privTempAPI(t)
	require.True(t, inside(root, api.boothState().dir), "booth folder %s is outside the profile %s", api.boothState().dir, root)
	require.True(t, inside(root, api.privateTemp("clips")), "clip folder outside the profile")
	require.NotEqual(t, filepath.Join(os.TempDir(), "echofog-booth"), api.boothState().dir)
}

func TestPrivateTempGoesAtStartAndStop(t *testing.T) {
	api, _ := privTempAPI(t)
	for _, kind := range []string{"clips", "booth"} {
		dir := api.privateTemp(kind)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "left.bin"), []byte("x"), 0o600))
	}
	api.clearPrivateTemp()
	_, err := os.Stat(filepath.Dir(api.privateTemp("clips")))
	require.True(t, os.IsNotExist(err), "the private temporary folder stayed: %v", err)
}

// What older builds left in the system's temporary folder is removed too.
func TestLegacyTempFoldersAreRemoved(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	for _, d := range []string{"echofog-clips", "echofog-booth"} {
		require.NoError(t, os.MkdirAll(filepath.Join(os.TempDir(), d), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(os.TempDir(), d, "old"), []byte("x"), 0o600))
	}
	purgeLegacyTemp()
	for _, d := range []string{"echofog-clips", "echofog-booth"} {
		_, err := os.Stat(filepath.Join(os.TempDir(), d))
		require.True(t, os.IsNotExist(err), "%s stayed", d)
	}
}

// StopNode itself clears the folder (not only the helper).
func TestStopNodeClearsPrivateTemp(t *testing.T) {
	api, _ := privTempAPI(t)
	dir := api.privateTemp("clips")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "clip-1.mp4"), []byte("x"), 0o600))
	api.StopNode()
	_, err := os.Stat(dir)
	require.True(t, os.IsNotExist(err), "a clip stayed after the node stopped: %v", err)
}
