package node_test

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/protection/core/identity"
	"github.com/echofog/echofog-core/pkg/node"
)

func protocol2(cfg *config.AppConfig) *config.AppConfig {
	cfg.Protocol = config.ProtocolV2
	return cfg
}

// started logs in and starts a node; the caller stops it.
func started(t *testing.T, cfg *config.AppConfig, password string) *node.Node {
	t.Helper()
	n := node.NewNode(context.Background(), cfg, "started")
	require.NoError(t, n.Login([]byte(password)))
	require.NoError(t, n.Start())
	return n
}

func oneStart(t *testing.T, cfg *config.AppConfig, password string) {
	t.Helper()
	started(t, cfg, password).Stop()
}

func hasDatabase(cfg *config.AppConfig) bool {
	for _, pattern := range []string{"MANIFEST", "*.vlog", "*.mem", "*.sst", "*.broken", "*.unwritten"} {
		if found, _ := filepath.Glob(filepath.Join(cfg.Storage.DatabasePath, pattern)); len(found) > 0 {
			return true
		}
	}
	return false
}

// holding names a file of the profile, the root file aside, that holds secret; "" if none does.
func holding(t *testing.T, cfg *config.AppConfig, secret []byte) string {
	t.Helper()
	found := ""
	require.NoError(t, filepath.WalkDir(filepath.Dir(cfg.Storage.DatabasePath), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == efk(cfg) {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(data, secret) {
			found = path
		}
		return nil
	}))
	return found
}

func put(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func TestANewProtocol2ProfileHasNoDatabase(t *testing.T) {
	defer node.SetRememberProtector(fakeProtector{user: "alice"})()
	cfg := protocol2(rememberProfile(t))
	opened := node.CountOpenings(t)

	reg := node.NewNode(context.Background(), cfg, "reg")
	_, err := reg.Register([]byte(oldPassword), []byte(""))
	require.NoError(t, err)
	reg.Stop()
	require.True(t, node.NewNode(context.Background(), cfg, "seen").IsRegistered())

	n := started(t, cfg, oldPassword)
	require.NoError(t, n.VerifyPassword([]byte(oldPassword)))
	_, err = n.TonRecoveryPhrase([]byte(oldPassword))
	require.NoError(t, err)
	require.NoError(t, n.RememberUnlock([]byte(oldPassword), false))
	require.NoError(t, n.ChangePassword([]byte(oldPassword), []byte("new-pass-1")))
	n.Stop()
	require.NoError(t, node.VerifyProfilePassword(cfg, []byte("new-pass-1")))
	again := node.NewNode(context.Background(), cfg, "remembered")
	_, err = again.LoginRemembered()
	require.NoError(t, err)
	again.Stop()

	root := make([]byte, 64)
	root[0] = 1
	linked := protocol2(rememberProfile(t))
	l := node.NewNode(context.Background(), linked, "linked")
	require.NoError(t, l.RecoverFromRoot(root, []byte(oldPassword)))
	l.Stop()

	require.Zero(t, opened.Load())
	for _, c := range []*config.AppConfig{cfg, linked} {
		require.NoDirExists(t, c.Storage.DatabasePath)
	}
}

// The database of an older build stays for three starts, for the way back; what the user received
// into it does not go with it.
func TestTheOldDatabaseIsRemovedAtTheThirdStart(t *testing.T) {
	p := newOldProfile(t)
	cfg := protocol2(p.cfg)
	profile := filepath.Dir(cfg.Storage.DatabasePath)
	put(t, filepath.Join(cfg.Storage.DatabasePath, "downloads", "photo.jpg"), "photo")
	put(t, cfg.Storage.DatabasePath+".backup-20261201-000000/000001.sst", "a copy made by a repair")
	put(t, filepath.Join(profile, "v2", "keep"), "the v2 store")

	for i := 1; i <= 2; i++ {
		oneStart(t, cfg, oldPassword)
		require.True(t, hasDatabase(cfg), "gone after start %d", i)
	}
	oneStart(t, cfg, oldPassword)
	require.False(t, hasDatabase(cfg))
	require.Empty(t, holding(t, cfg, p.record.EncryptedData[:32]), "only the root file may hold the sealed root")
	moved, err := os.ReadFile(filepath.Join(profile, "downloads", "photo.jpg"))
	require.NoError(t, err)
	require.Equal(t, "photo", string(moved))
	require.FileExists(t, filepath.Join(profile, "v2", "keep"))
	left, err := filepath.Glob(cfg.Storage.DatabasePath + ".backup-*")
	require.NoError(t, err)
	require.Empty(t, left)

	opened := node.CountOpenings(t)
	oneStart(t, cfg, oldPassword)
	require.Zero(t, opened.Load())
}

func TestAfterANewPasswordNothingOnDiskOpensWithTheOld(t *testing.T) {
	p := newOldProfile(t)
	cfg := protocol2(p.cfg)
	n := started(t, cfg, oldPassword)
	put(t, efk(cfg)+".bad", string(p.record.Salt))
	put(t, cfg.Storage.DatabasePath+".backup-20261201-000000/000001.vlog", string(p.record.Salt))
	require.NoError(t, n.ChangePassword([]byte(oldPassword), []byte("new-pass-1")))
	n.Stop()

	require.False(t, hasDatabase(cfg))
	require.Empty(t, holding(t, cfg, p.record.Salt))
	file, err := os.ReadFile(efk(cfg))
	require.NoError(t, err)
	require.NotContains(t, string(file), string(p.record.Salt))
	_, err = loggedIn(t, cfg, oldPassword)
	require.Error(t, err)
	_, err = loggedIn(t, cfg, "new-pass-1")
	require.NoError(t, err)
}

func TestARemovalCutShortIsFinishedAtTheNextStart(t *testing.T) {
	t.Run("half removed", func(t *testing.T) {
		p := newOldProfile(t)
		cfg := protocol2(p.cfg)
		oneStart(t, cfg, oldPassword)
		put(t, efk(cfg)+".removing", "")
		require.NoError(t, os.Remove(filepath.Join(cfg.Storage.DatabasePath, "MANIFEST")))
		opened := node.CountOpenings(t)

		oneStart(t, cfg, oldPassword)
		require.False(t, hasDatabase(cfg))
		require.NoFileExists(t, efk(cfg)+".removing")
		require.Zero(t, opened.Load(), "a half removed database must not be opened")
	})
	t.Run("never while the file is unsound", func(t *testing.T) {
		p := newOldProfile(t)
		cfg := protocol2(p.cfg)
		root, err := loggedIn(t, cfg, oldPassword)
		require.NoError(t, err)
		put(t, efk(cfg)+".removing", "")
		damage(t, efk(cfg))

		again, err := loggedIn(t, cfg, oldPassword)
		require.NoError(t, err, "the database is what holds the identity here")
		require.Equal(t, root, again)
		require.True(t, hasDatabase(cfg))
	})
	t.Run("stopped between the new password and the removal", func(t *testing.T) {
		cfg := protocol2(rememberProfile(t))
		reg := node.NewNode(context.Background(), cfg, "reg")
		_, err := reg.Register([]byte("new-pass-1"), []byte(""))
		require.NoError(t, err)
		reg.Stop()
		olderRecord, _ := olderBuildSeals(t, cfg, oldPassword)
		put(t, efk(cfg)+".removing", "")

		oneStart(t, cfg, "new-pass-1")
		require.False(t, hasDatabase(cfg))
		require.Empty(t, holding(t, cfg, olderRecord.Salt))
	})
}

// An older build run again knows only the database: while the file is a copy of its record, what it
// wrote there since is the profile.
func TestWhatAnOlderBuildSealedSinceIsTakenOver(t *testing.T) {
	for name, cfgOf := range map[string]func(*config.AppConfig) *config.AppConfig{
		"protocol 1": func(c *config.AppConfig) *config.AppConfig { return c },
		"protocol 2": protocol2,
	} {
		t.Run(name, func(t *testing.T) {
			p := newOldProfile(t)
			cfg := cfgOf(p.cfg)
			before, err := loggedIn(t, cfg, oldPassword)
			require.NoError(t, err)
			record, _ := olderBuildSeals(t, cfg, "older-pass")

			after, err := loggedIn(t, cfg, "older-pass")
			require.NoError(t, err)
			require.NotEqual(t, before, after, "restored there to another identity")
			data, err := os.ReadFile(efk(cfg))
			require.NoError(t, err)
			require.Contains(t, string(data), string(record.Salt))
			_, err = loggedIn(t, cfg, oldPassword)
			require.Error(t, err)
		})
	}
}

// A record that the password does not open is not taken over, however it differs: it may be what a
// repair of the database left. The database then stays, the record in it may be the newer one.
func TestARecordThePasswordDoesNotOpenReplacesNothing(t *testing.T) {
	p := newOldProfile(t)
	cfg := protocol2(p.cfg)
	oneStart(t, cfg, oldPassword)
	before, err := os.ReadFile(efk(cfg))
	require.NoError(t, err)
	olderBuildSeals(t, cfg, "another-pass")

	for range 4 {
		oneStart(t, cfg, oldPassword)
	}
	after, err := os.ReadFile(efk(cfg))
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.True(t, hasDatabase(cfg))
}

func TestProtocol1KeepsItsDatabase(t *testing.T) {
	p := newOldProfile(t)
	inDatabase(t, p.cfg, func(txn *badger.Txn) error { return txn.Set([]byte("contacts:alice"), []byte("x")) })
	n := node.NewNode(context.Background(), p.cfg, "v1")
	require.NoError(t, n.Login([]byte(oldPassword)))
	require.NoError(t, n.ChangePassword([]byte(oldPassword), []byte("new-pass-1")))
	n.Stop()
	_, err := loggedIn(t, p.cfg, "new-pass-1")
	require.NoError(t, err)

	require.True(t, hasDatabase(p.cfg))
	require.False(t, recordLeft(t, p.cfg))
	inDatabase(t, p.cfg, func(txn *badger.Txn) error {
		_, err := txn.Get([]byte("contacts:alice"))
		require.NoError(t, err)
		_, err = txn.Get([]byte(identity.RootRecordKey))
		require.Error(t, err)
		return nil
	})
}
