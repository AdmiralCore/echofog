package node_test

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/protection/core/identity"
	"github.com/echofog/echofog-core/pkg/node"
)

const oldPassword = "right-pass"

// oldProfile is a profile as the builds before the root file left it: the root, sealed with the
// password, is a record of the database. It is written here by hand so that it stays what those
// builds wrote, whatever this one does.
type oldProfile struct {
	cfg    *config.AppConfig
	record *identity.IdentityKeysInStorage
	key    []byte // what the password becomes
}

func newOldProfile(t *testing.T) oldProfile {
	t.Helper()
	cfg := rememberProfile(t)
	record, key := olderBuildSeals(t, cfg, oldPassword)
	return oldProfile{cfg: cfg, record: record, key: key}
}

// olderBuildSeals writes a new root, sealed with password, as the record of cfg's database.
func olderBuildSeals(t *testing.T, cfg *config.AppConfig, password string) (*identity.IdentityKeysInStorage, []byte) {
	t.Helper()
	root, salt, nonce := make([]byte, 64), make([]byte, 32), make([]byte, chacha20poly1305.NonceSizeX)
	for _, b := range [][]byte{root, salt, nonce} {
		_, err := rand.Read(b)
		require.NoError(t, err)
	}
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, 32)
	aead, err := chacha20poly1305.NewX(key)
	require.NoError(t, err)
	record := &identity.IdentityKeysInStorage{
		EncryptedData: aead.Seal(nil, nonce, root, nil), Salt: salt, Nonce: nonce, Algorithm: "argon2id-t3-chacha20",
	}
	raw, err := proto.Marshal(record)
	require.NoError(t, err)
	inDatabase(t, cfg, func(txn *badger.Txn) error { return txn.Set([]byte(identity.RootRecordKey), raw) })
	return record, key
}

func inDatabase(t *testing.T, cfg *config.AppConfig, do func(*badger.Txn) error) {
	t.Helper()
	db, err := badger.Open(badger.DefaultOptions(cfg.Storage.DatabasePath).WithLogger(nil))
	require.NoError(t, err)
	err = db.Update(do)
	require.NoError(t, db.Close())
	require.NoError(t, err)
}

func recordLeft(t *testing.T, cfg *config.AppConfig) bool {
	t.Helper()
	left := false
	inDatabase(t, cfg, func(txn *badger.Txn) error {
		_, err := txn.Get([]byte(identity.RootRecordKey))
		left = err == nil
		return nil
	})
	return left
}

func efk(cfg *config.AppConfig) string {
	return filepath.Join(filepath.Dir(cfg.Storage.DatabasePath), "identity.efk")
}

// fileVersion reads the root file, which must be sound, and returns its version.
func fileVersion(t *testing.T, cfg *config.AppConfig) byte {
	t.Helper()
	data, err := os.ReadFile(efk(cfg))
	require.NoError(t, err)
	require.NoError(t, identity.CheckRootFile(data))
	return data[4]
}

// loggedIn logs in, returns the root the keys come from and closes the node again.
func loggedIn(t *testing.T, cfg *config.AppConfig, password string) ([]byte, error) {
	t.Helper()
	n := node.NewNode(context.Background(), cfg, "login")
	defer n.Stop()
	if err := n.Login([]byte(password)); err != nil {
		return nil, err
	}
	key, chain, err := n.V2Master()
	require.NoError(t, err)
	return append(key, chain...), nil
}

func damage(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	data = data[:len(data)/2]
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return data
}

// The first login copies the record to the file as it is, and from then on the file is the one read.
func TestAnOldProfileMovesItsRootToTheFile(t *testing.T) {
	p := newOldProfile(t)
	root, err := loggedIn(t, p.cfg, oldPassword)
	require.NoError(t, err)

	require.Equal(t, byte(1), fileVersion(t, p.cfg))
	moved, err := os.ReadFile(efk(p.cfg))
	require.NoError(t, err)
	require.Contains(t, string(moved), string(p.record.Salt)+string(p.record.Nonce)+string(p.record.EncryptedData))
	require.True(t, recordLeft(t, p.cfg), "an older build can still open the profile")

	again, err := loggedIn(t, p.cfg, oldPassword)
	require.NoError(t, err)
	require.Equal(t, root, again)

	inDatabase(t, p.cfg, func(txn *badger.Txn) error { return txn.Delete([]byte(identity.RootRecordKey)) })
	alone, err := loggedIn(t, p.cfg, oldPassword)
	require.NoError(t, err)
	require.Equal(t, root, alone)
	_, err = loggedIn(t, p.cfg, "typo")
	require.Error(t, err)
}

func TestARememberedUnlockOfAnOldProfileOpensBeforeAndAfterTheMove(t *testing.T) {
	protector := fakeProtector{user: "alice"}
	defer node.SetRememberProtector(protector)()
	p := newOldProfile(t)
	dir := filepath.Dir(p.cfg.Storage.DatabasePath)
	sealed, err := protector.Protect(append([]byte("EFU1\x00"), p.key...),
		[]byte("echofog remembered unlock v1\x00"+filepath.Base(dir)))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "remembered-unlock"), sealed, 0o600))

	for _, when := range []string{"the start that moves the root", "the start after it"} {
		n := node.NewNode(context.Background(), p.cfg, "remembered")
		_, err := n.LoginRemembered()
		require.NoError(t, err, when)
		n.Stop()
		require.Equal(t, byte(1), fileVersion(t, p.cfg), when)
	}
}

// Whatever the move is cut short at, the profile opens, and a later start finishes it.
func TestAMoveCutShortLeavesTheProfileOpen(t *testing.T) {
	t.Run("the file cannot be written", func(t *testing.T) {
		p := newOldProfile(t)
		require.NoError(t, os.MkdirAll(filepath.Join(efk(p.cfg)+".tmp", "x"), 0o700))
		root, err := loggedIn(t, p.cfg, oldPassword)
		require.NoError(t, err)
		require.NoFileExists(t, efk(p.cfg))

		require.NoError(t, os.RemoveAll(efk(p.cfg)+".tmp"))
		again, err := loggedIn(t, p.cfg, oldPassword)
		require.NoError(t, err)
		require.Equal(t, root, again)
		require.Equal(t, byte(1), fileVersion(t, p.cfg))
	})
	t.Run("stopped before the rename", func(t *testing.T) {
		p := newOldProfile(t)
		require.NoError(t, os.WriteFile(efk(p.cfg)+".tmp", []byte("torn"), 0o600))
		_, err := loggedIn(t, p.cfg, oldPassword)
		require.NoError(t, err)
		require.Equal(t, byte(1), fileVersion(t, p.cfg))
		require.NoFileExists(t, efk(p.cfg)+".tmp")
	})
	t.Run("the file is damaged", func(t *testing.T) {
		p := newOldProfile(t)
		root, err := loggedIn(t, p.cfg, oldPassword)
		require.NoError(t, err)
		bad := damage(t, efk(p.cfg))

		again, err := loggedIn(t, p.cfg, oldPassword)
		require.NoError(t, err)
		require.Equal(t, root, again)
		require.Equal(t, byte(1), fileVersion(t, p.cfg))
		kept, err := os.ReadFile(efk(p.cfg) + ".bad")
		require.NoError(t, err)
		require.Equal(t, bad, kept)
	})
}

func TestANewPasswordIsWrittenToTheFileOnly(t *testing.T) {
	p := newOldProfile(t)
	n := node.NewNode(context.Background(), p.cfg, "change")
	require.NoError(t, n.Login([]byte(oldPassword)))
	require.NoError(t, n.ChangePassword([]byte(oldPassword), []byte("new-pass-1")))
	n.Stop()

	require.Equal(t, byte(2), fileVersion(t, p.cfg))
	require.False(t, recordLeft(t, p.cfg), "the record still opens to the old password")
	_, err := loggedIn(t, p.cfg, oldPassword)
	require.Error(t, err)
	_, err = loggedIn(t, p.cfg, "new-pass-1")
	require.NoError(t, err)

	damage(t, efk(p.cfg))
	_, err = loggedIn(t, p.cfg, oldPassword)
	require.Error(t, err, "a damaged file must not bring the old password back")
	require.FileExists(t, efk(p.cfg), "there is nothing to move again from: the file stays for repair")
}

func TestANewProfileKeepsItsRootInTheFile(t *testing.T) {
	cfg := rememberProfile(t)
	n := node.NewNode(context.Background(), cfg, "reg")
	_, err := n.Register([]byte(oldPassword), []byte(""))
	require.NoError(t, err)
	n.Stop()
	require.Equal(t, byte(2), fileVersion(t, cfg))
	require.False(t, recordLeft(t, cfg))

	// the database is not what makes the profile any more: without it nothing may register over it
	require.NoError(t, os.RemoveAll(cfg.Storage.DatabasePath))
	again := node.NewNode(context.Background(), cfg, "second")
	defer again.Stop()
	require.True(t, again.IsRegistered())
	_, err = again.Register([]byte("other-pass"), []byte(""))
	require.Error(t, err)
	_, err = loggedIn(t, cfg, oldPassword)
	require.NoError(t, err)
}

// Two databases side by side in one folder are two profiles: neither takes the other's file.
func TestDatabasesNotNamedDbKeepTheirOwnFiles(t *testing.T) {
	dir := t.TempDir()
	roots := map[string][]byte{}
	for _, name := range []string{"alice", "bob"} {
		cfg := rememberProfile(t)
		cfg.Storage.DatabasePath = filepath.Join(dir, name)
		n := node.NewNode(context.Background(), cfg, name)
		_, err := n.Register([]byte(oldPassword), []byte(""))
		require.NoError(t, err)
		n.Stop()
		roots[name], err = loggedIn(t, cfg, oldPassword)
		require.NoError(t, err)
		require.FileExists(t, filepath.Join(dir, name+".identity.efk"))
	}
	require.NotEqual(t, roots["alice"], roots["bob"])
}
