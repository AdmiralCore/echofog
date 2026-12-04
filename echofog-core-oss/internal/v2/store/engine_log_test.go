package store

import (
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The engine of an opened store has one logger: it says that a compaction failed, and none of its
// lines carries a path or a key of the profile.
func TestTheOpenedStoreSaysThatACompactionFailed(t *testing.T) {
	log := &lockedBuffer{}
	st, err := Open(Options{Dir: t.TempDir(), Key: testKey(t, 11), Log: slog.New(slog.NewTextHandler(log, nil))})
	require.NoError(t, err)
	defer func() { require.NoError(t, st.Close()) }()
	engine := st.db.Opts().Logger

	engine.Warningf("While running doCompact: [Compactor: 1] LOG Compact 0->6 [000001 .] FAILED. err: %v",
		errors.New("open /home/someone/profile/000007.sst: permission denied"))
	assert.Contains(t, log.String(), "compaction failed")
	assert.Contains(t, log.String(), "permission denied")

	engine.Errorf("writing %s: %v", "/home/someone/profile/000008.vlog", errors.New("no space left on device"))
	assert.Contains(t, log.String(), "engine error")
	assert.Contains(t, log.String(), "no space left on device")
	assert.NotContains(t, log.String(), "someone")
	assert.NotContains(t, log.String(), ".vlog")
}
