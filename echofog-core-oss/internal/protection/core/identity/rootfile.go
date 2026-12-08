package identity

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/awnumar/memguard"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
	"google.golang.org/protobuf/proto"
)

// The sealed identity root, the one thing the app password protects, as bytes:
//
//	"EFI1" | version | passes u32 | memory KiB u32 | lanes | salt 32 | nonce 24 | sealed root 80 | SHA-256
//
// Version 1 is the record older builds kept in the database, copied as it is: nothing but the root
// is authenticated. Version 2 authenticates everything before the sealed root with it, so the
// password setting cannot be turned down by editing the file. The checksum is no protection
// against anyone: it tells a damaged file from a wrong password.

// RootRecordKey is where the identity keeps the sealed root in its storage.
const RootRecordKey = "system:identity:root"

var (
	// ErrRootDamaged: the sealed root is not whole, or asks for a setting no build writes.
	ErrRootDamaged = errors.New("the identity file is damaged")
	// ErrRootVersion: a later build wrote the sealed root.
	ErrRootVersion = errors.New("the identity file was written by a newer version")
)

const (
	rootMagic       = "EFI1"
	rootCopied      = 1 // as the database held it
	rootBound       = 2 // the header is authenticated with the root
	rootLen         = 64
	rootSaltLen     = 32
	rootSealedLen   = rootLen + chacha20poly1305.Overhead
	rootHeaderLen   = len(rootMagic) + 1 + 4 + 4 + 1 + rootSaltLen + chacha20poly1305.NonceSizeX
	rootFileLen     = rootHeaderLen + rootSealedLen + sha256.Size
	rootFileMaxRead = 4096 // anything longer is not a root file; it is not read whole
)

// kdfParams is the Argon2id setting of a sealed root.
type kdfParams struct {
	time   uint32
	memory uint32 // KiB
	lanes  uint8
}

var (
	kdfNow   = kdfParams{time: 3, memory: 64 * 1024, lanes: 4}
	kdfFirst = kdfParams{time: 1, memory: 64 * 1024, lanes: 4} // what the first builds wrote
)

// The names the database records carry for those settings.
const (
	kdfCurrent = "argon2id-t3-chacha20"
	kdfT1      = "argon2id-chacha20"
)

// What a root file may ask for. Below: less than any build wrote, or than version 2 is written
// with. Above: a file must not make a login take minutes or the memory of the machine.
const (
	kdfMaxTime   = 10
	kdfMaxMemory = 1024 * 1024
	kdfMaxLanes  = 16
)

func (p kdfParams) allowed(version byte) bool {
	least := kdfFirst
	if version == rootBound {
		least = kdfNow
	}
	return p.time >= least.time && p.time <= kdfMaxTime &&
		p.memory >= least.memory && p.memory <= kdfMaxMemory &&
		p.lanes >= 1 && p.lanes <= kdfMaxLanes
}

type sealedRoot struct {
	version byte
	kdf     kdfParams
	salt    []byte
	nonce   []byte
	sealed  []byte
}

func (r *sealedRoot) passwordKey(passphrase []byte) []byte {
	return argon2.IDKey(passphrase, r.salt, r.kdf.time, r.kdf.memory, r.kdf.lanes, chacha20poly1305.KeySize)
}

func (r *sealedRoot) header() []byte {
	h := make([]byte, 0, rootHeaderLen)
	h = append(append(h, rootMagic...), r.version)
	h = binary.BigEndian.AppendUint32(h, r.kdf.time)
	h = binary.BigEndian.AppendUint32(h, r.kdf.memory)
	h = append(h, r.kdf.lanes)
	return append(append(h, r.salt...), r.nonce...)
}

func (r *sealedRoot) authenticated() []byte {
	if r.version == rootBound {
		return r.header()
	}
	return nil
}

func (r *sealedRoot) encode() []byte {
	out := append(r.header(), r.sealed...)
	sum := sha256.Sum256(out)
	return append(out, sum[:]...)
}

// open unseals the root with key, what the password becomes. A key that does not fit gives
// ErrInvalidPass. The caller wipes the root.
func (r *sealedRoot) open(key []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	root, err := aead.Open(nil, r.nonce, r.sealed, r.authenticated())
	if err != nil {
		return nil, ErrInvalidPass
	}
	if len(root) != rootLen {
		memguard.WipeBytes(root)
		return nil, errors.New("invalid key length in storage")
	}
	return root, nil
}

// sealRoot seals root under passphrase with a new salt, at the current setting.
func sealRoot(root, passphrase []byte, random io.Reader) (*sealedRoot, error) {
	r := &sealedRoot{version: rootBound, kdf: kdfNow,
		salt: make([]byte, rootSaltLen), nonce: make([]byte, chacha20poly1305.NonceSizeX)}
	for _, b := range [][]byte{r.salt, r.nonce} {
		if _, err := io.ReadFull(random, b); err != nil {
			return nil, fmt.Errorf("no randomness to seal the identity: %w", err)
		}
	}
	key := r.passwordKey(passphrase)
	defer memguard.WipeBytes(key)
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	r.sealed = aead.Seal(nil, r.nonce, root, r.authenticated())
	return r, nil
}

// parseRoot reads a sealed root: the bytes of a root file, or the record older builds wrote.
func parseRoot(data []byte) (*sealedRoot, error) {
	if bytes.HasPrefix(data, []byte(rootMagic)) {
		return parseRootFile(data)
	}
	return parseRootRecord(data)
}

func parseRootFile(data []byte) (*sealedRoot, error) {
	if len(data) <= len(rootMagic) || !bytes.HasPrefix(data, []byte(rootMagic)) || len(data) < sha256.Size {
		return nil, ErrRootDamaged
	}
	body, sum := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	if want := sha256.Sum256(body); !bytes.Equal(want[:], sum) {
		return nil, ErrRootDamaged
	}
	version := data[len(rootMagic)]
	if version != rootCopied && version != rootBound {
		return nil, ErrRootVersion
	}
	if len(data) != rootFileLen {
		return nil, ErrRootDamaged
	}
	p := data[len(rootMagic)+1:]
	r := &sealedRoot{version: version, kdf: kdfParams{
		time: binary.BigEndian.Uint32(p), memory: binary.BigEndian.Uint32(p[4:]), lanes: p[8],
	}}
	p = p[9:]
	r.salt, p = bytes.Clone(p[:rootSaltLen]), p[rootSaltLen:]
	r.nonce, p = bytes.Clone(p[:chacha20poly1305.NonceSizeX]), p[chacha20poly1305.NonceSizeX:]
	r.sealed = bytes.Clone(p[:rootSealedLen])
	if !r.kdf.allowed(version) {
		return nil, ErrRootDamaged
	}
	return r, nil
}

func parseRootRecord(data []byte) (*sealedRoot, error) {
	var rec IdentityKeysInStorage
	if err := proto.Unmarshal(data, &rec); err != nil {
		return nil, errors.Join(ErrRootDamaged, err)
	}
	r := &sealedRoot{version: rootCopied, salt: rec.Salt, nonce: rec.Nonce, sealed: rec.EncryptedData}
	switch rec.Algorithm {
	case kdfCurrent:
		r.kdf = kdfNow
	case kdfT1, "":
		r.kdf = kdfFirst
	default:
		return nil, ErrRootVersion
	}
	if len(r.salt) != rootSaltLen || len(r.nonce) != chacha20poly1305.NonceSizeX || len(r.sealed) != rootSealedLen {
		return nil, ErrRootDamaged
	}
	return r, nil
}

// CheckRootFile says whether data is a whole root file this build reads: nil, ErrRootDamaged or
// ErrRootVersion. It takes no password and so says nothing about which one fits.
func CheckRootFile(data []byte) error {
	_, err := parseRootFile(data)
	return err
}

// CopyRoot turns the record an older build kept in the database into the bytes of a root file,
// with the same salt, so the password and a remembered unlock go on opening it. key, what the
// password becomes, proves that the copy opens to the very root the record holds.
func CopyRoot(record, key []byte) ([]byte, error) {
	from, err := parseRootRecord(record)
	if err != nil {
		return nil, err
	}
	data := from.encode()
	to, err := parseRootFile(data)
	if err != nil {
		return nil, fmt.Errorf("the copy of the identity record does not read back: %w", err)
	}
	want, err := from.open(key)
	if err != nil {
		return nil, err
	}
	defer memguard.WipeBytes(want)
	got, err := to.open(key)
	if err != nil {
		return nil, fmt.Errorf("the copy of the identity record does not open: %w", err)
	}
	defer memguard.WipeBytes(got)
	if subtle.ConstantTimeCompare(want, got) != 1 {
		return nil, errors.New("the copy of the identity record holds another root")
	}
	return data, nil
}

// RootFileOfRecord is the root file a record of an older build copies to. Unlike CopyRoot it is
// not proved to open: it is for telling whether the record is still the one that was copied.
func RootFileOfRecord(record []byte) ([]byte, error) {
	r, err := parseRootRecord(record)
	if err != nil {
		return nil, err
	}
	return r.encode(), nil
}

// RecordKey is what passphrase becomes for a record of an older build; CopyRoot proves whether it
// opens the record.
func RecordKey(record, passphrase []byte) ([]byte, error) {
	r, err := parseRootRecord(record)
	if err != nil {
		return nil, err
	}
	return r.passwordKey(passphrase), nil
}

// IsCopiedRootFile says that data is a sound root file still holding the root as an older build
// sealed it: no password has been written to it since.
func IsCopiedRootFile(data []byte) bool {
	r, err := parseRootFile(data)
	return err == nil && r.version == rootCopied
}

// ReadRootFile reads the root file at path. It does not check it (see CheckRootFile).
func ReadRootFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, rootFileMaxRead))
}

// WriteRootFile puts data at path whole or not at all: it is written beside it, flushed to the
// disk, read back and only then given the name, and the name is flushed too: what is deleted on
// the strength of this file must not outlast it after a power cut. No copy of what was there before is kept, which
// would go on opening to the old password.
func WriteRootFile(path string, data []byte) (err error) {
	if err := CheckRootFile(data); err != nil {
		return fmt.Errorf("refusing to write the identity file: %w", err)
	}
	tmp := path + ".tmp"
	defer func() {
		if err != nil {
			if rm := os.Remove(tmp); rm != nil && !errors.Is(rm, os.ErrNotExist) {
				err = errors.Join(err, rm)
			}
			err = fmt.Errorf("writing the identity file: %w", err)
		}
	}()
	if err := writeFlushed(tmp, data); err != nil {
		return err
	}
	back, err := ReadRootFile(tmp)
	if err != nil {
		return err
	}
	if !bytes.Equal(back, data) {
		return errors.New("what was written does not read back")
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

func writeFlushed(path string, data []byte) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}
