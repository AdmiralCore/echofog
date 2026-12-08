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

// Proofs of the findings of the review of the identity file. Each is skipped until its fix; remove the Skip to see it fail.

func TestReviewANewPasswordRemovesTheDatabaseWhenTheFileWasNeverMade(t *testing.T) {
	t.Skip("SEC-REVIEW-IDENTITY 1: the removal is decided before the new password writes the file")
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
	t.Skip("SEC-REVIEW-IDENTITY 2: the copies are looked up by a pattern made of the path")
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
	t.Skip("SEC-REVIEW-IDENTITY 3: restore --force keeps the copies of a repair of the replaced identity")
	p := newOldProfile(t)
	copyDir := p.cfg.Storage.DatabasePath + ".backup-20261201-000000"
	put(t, filepath.Join(copyDir, "000001.vlog"), string(p.record.Salt))

	require.NoError(t, node.RemoveIdentityFiles(p.cfg))
	require.NoDirExists(t, copyDir)
}

func TestReviewADamagedIdentityFileIsNotCalledAWrongPassword(t *testing.T) {
	t.Skip("SEC-REVIEW-IDENTITY 4: every failure of the check reads as a wrong password, and a database appears")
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
