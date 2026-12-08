package node_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/protection/core/identity"
	"github.com/echofog/echofog-core/pkg/node"
)

// Cases from the review of the identity file.

func TestReviewANewPasswordRemovesTheDatabaseWhenTheFileWasNeverMade(t *testing.T) {
	p := newOldProfile(t)
	cfg := protocol2(p.cfg)
	require.NoError(t, os.MkdirAll(filepath.Join(efk(cfg)+".tmp", "x"), 0o700)) // the move at login fails
	n := started(t, cfg, oldPassword)
	require.NoError(t, os.RemoveAll(efk(cfg)+".tmp"))
	require.NoError(t, n.ChangePassword([]byte(oldPassword), []byte("new-pass-1")))
	n.Stop()

	require.Empty(t, holding(t, cfg, p.record.Salt), "the record the old password opens is still on disk")
}

func TestReviewCopiesOfARepairAreRemovedWhateverTheFolderIsCalled(t *testing.T) {
	cfg := protocol2(rememberProfile(t))
	cfg.Storage.DatabasePath = filepath.Join(t.TempDir(), "home[1]", "db")
	require.NoError(t, os.MkdirAll(cfg.Storage.DatabasePath, 0o700))
	olderBuildSeals(t, cfg, oldPassword)
	n := started(t, cfg, oldPassword)
	copyDir := cfg.Storage.DatabasePath + ".backup-20261201-000000"
	put(t, filepath.Join(copyDir, "000001.vlog"), "sealed with the old password")
	require.NoError(t, n.ChangePassword([]byte(oldPassword), []byte("new-pass-1")))
	n.Stop()

	require.NoDirExists(t, copyDir)
}

func TestReviewReplacingTheIdentityRemovesCopiesOfARepair(t *testing.T) {
	p := newOldProfile(t)
	copyDir := p.cfg.Storage.DatabasePath + ".backup-20261201-000000"
	put(t, filepath.Join(copyDir, "000001.vlog"), string(p.record.Salt))

	require.NoError(t, node.RemoveIdentityFiles(p.cfg))
	require.NoDirExists(t, copyDir)
}

func TestReviewADamagedIdentityFileIsNotCalledAWrongPassword(t *testing.T) {
	cfg := protocol2(rememberProfile(t))
	reg := node.NewNode(context.Background(), cfg, "reg")
	_, err := reg.Register([]byte("new-pass-1"), []byte(""))
	require.NoError(t, err)
	reg.Stop()
	damage(t, efk(cfg))

	err = node.VerifyProfilePassword(cfg, []byte("new-pass-1"))
	require.ErrorIs(t, err, identity.ErrRootDamaged)
	require.False(t, hasDatabase(cfg), "checking a password made a database of protocol 1")
}
