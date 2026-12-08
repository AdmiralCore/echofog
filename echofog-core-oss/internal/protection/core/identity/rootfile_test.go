package identity

import (
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Offsets of the root file: magic, version, t, memory, lanes, salt, nonce, sealed root, checksum.
const (
	atVersion = 4
	atTime    = 5
	atMemory  = 9
	atSalt    = 14
	fileSize  = 4 + 1 + 4 + 4 + 1 + 32 + 24 + 80 + 32
)

// sealedFile makes an identity, saves it under pass and returns what was written.
func sealedFile(t *testing.T, pass string) []byte {
	t.Helper()
	st := NewMockStorage()
	id := NewProtectedIdentity(st)
	_, err := id.GenerateNewIdentity(nil)
	require.NoError(t, err)
	require.NoError(t, id.Save([]byte(pass)))
	data, err := st.Get([]byte(RootRecordKey))
	require.NoError(t, err)
	return data
}

// altered is data changed by edit, with the checksum made to match: what someone writing the file
// on purpose would leave.
func altered(data []byte, edit func([]byte)) []byte {
	out := append([]byte(nil), data...)
	edit(out)
	sum := sha256.Sum256(out[:len(out)-sha256.Size])
	copy(out[len(out)-sha256.Size:], sum[:])
	return out
}

func load(t *testing.T, data []byte, pass string) error {
	t.Helper()
	st := NewMockStorage()
	require.NoError(t, st.Set([]byte(RootRecordKey), data))
	return NewProtectedIdentity(st).Load([]byte(pass))
}

func TestASavedRootIsAVersion2File(t *testing.T) {
	data := sealedFile(t, "right-pass")
	require.Len(t, data, fileSize)
	require.Equal(t, "EFI1", string(data[:4]))
	require.Equal(t, byte(2), data[atVersion])
	require.NoError(t, CheckRootFile(data))
	require.NoError(t, load(t, data, "right-pass"))
	require.ErrorIs(t, load(t, data, "typo"), ErrInvalidPass)
}

// A setting outside what builds write is refused before it is worked: no Argon2id is run at it.
func TestASettingOutsideTheLimitsIsRefused(t *testing.T) {
	data := sealedFile(t, "right-pass")
	for name, edit := range map[string]func([]byte){
		"fewer passes":    func(b []byte) { binary.BigEndian.PutUint32(b[atTime:], 1) },
		"less memory":     func(b []byte) { binary.BigEndian.PutUint32(b[atMemory:], 8*1024) },
		"too much memory": func(b []byte) { binary.BigEndian.PutUint32(b[atMemory:], 4*1024*1024) },
		"endless passes":  func(b []byte) { binary.BigEndian.PutUint32(b[atTime:], 1<<30) },
		"no lanes":        func(b []byte) { b[atMemory+4] = 0 },
		"too many lanes":  func(b []byte) { b[atMemory+4] = 255 },
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, CheckRootFile(altered(data, edit)), ErrRootDamaged)
		})
	}
}

// Within the limits the header is authenticated: an edit of it opens with no password.
func TestAnAlteredHeaderOpensWithNoPassword(t *testing.T) {
	data := sealedFile(t, "right-pass")
	for name, edit := range map[string]func([]byte){
		"another salt":         func(b []byte) { b[atSalt]++ },
		"more passes":          func(b []byte) { binary.BigEndian.PutUint32(b[atTime:], 4) },
		"said to be version 1": func(b []byte) { b[atVersion] = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, load(t, altered(data, edit), "right-pass"), ErrInvalidPass)
		})
	}
}

func TestADamagedFileIsToldFromAWrongPassword(t *testing.T) {
	data := sealedFile(t, "right-pass")
	flipped := append([]byte(nil), data...)
	flipped[len(flipped)-40] ^= 1
	for name, bad := range map[string][]byte{
		"empty": nil, "cut short": data[:fileSize/2], "one bit": flipped, "longer": append(append([]byte(nil), data...), 0),
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, CheckRootFile(bad), ErrRootDamaged)
		})
	}
	newer := altered(data, func(b []byte) { b[atVersion] = 3 })
	require.ErrorIs(t, CheckRootFile(newer), ErrRootVersion, "a newer format is not damage")
}

func TestWriteRootFileReplacesWholeOrNotAtAll(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "identity.efk")
	first, second := sealedFile(t, "first-pass"), sealedFile(t, "second-pass")
	require.NoError(t, WriteRootFile(path, first))

	// the temporary file cannot be made: the old file stays as it was
	require.NoError(t, os.MkdirAll(filepath.Join(path+".tmp", "x"), 0o700))
	require.Error(t, WriteRootFile(path, second))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, first, got)
	require.NoError(t, os.RemoveAll(path+".tmp"))

	// a temporary file torn by an earlier crash is in nobody's way
	require.NoError(t, os.WriteFile(path+".tmp", []byte("torn"), 0o600))
	require.NoError(t, WriteRootFile(path, second))
	got, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, second, got)
	left, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, left, 1, "no temporary or backup copy stays")

	require.Error(t, WriteRootFile(path, []byte("not a root file")))
}
