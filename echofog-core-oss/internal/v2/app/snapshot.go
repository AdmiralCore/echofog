package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

// Group snapshots (.fogzip), protocol 2 (T11.3e). A member hands a newcomer a file instead of (or with)
// a link: the group's invitation and the signed events of its log (members, roles, channels, threads,
// messages), sealed with a password the member tells the newcomer apart, or, when the password is
// empty, with the group's own key (its genesis digest) so that anyone who has the file opens it.
// Importing joins by the invitation, as the link does, and takes every event in as history, weighed as
// one that a member sends by sync: a changed event, or one nobody in the group may write, is dropped.
// The file can be passed around, never changed. It cannot let the newcomer in: the group's members
// decide that, as with a link.
//
//	"FOGZIP2\n" | salt (16) | nonce (24) | XChaCha20-Poly1305(gzip(JSON)), key = Argon2id(password, salt)
//	"FOGZIP3\n" | group key (32) | salt (16) | nonce (24) | XChaCha20-Poly1305(gzip(JSON)),
//	  key = Argon2id(group key, salt), AAD = magic ‖ group key
//
// The magic is the version of the file's format: it tells a file with a password from one without, and
// both carry the same JSON. Any password is a password, including one character; an empty one is the
// flag of "no password", and only then is the file of the third version. The file of v1 ("FOGZIP1\n")
// is another format and is not taken: ErrSnapshotVersion, for the screen "made by another version"
// (T11.5).

var (
	// ErrSnapshotFile reports a file that is not a group snapshot, or a wrong password: one error for both.
	ErrSnapshotFile = errors.New("app: not a group file, or the password is wrong")
	// ErrSnapshotVersion reports a snapshot made by another version of the protocol (the v1 file).
	ErrSnapshotVersion = errors.New("app: the group file was made by another version")
)

const (
	snapMagic       = "FOGZIP2\n" // sealed with a password
	snapMagicNoPass = "FOGZIP3\n" // sealed with the group's key: anybody with the file opens it
	snapMagicStem   = "FOGZIP"
	snapGroupKey    = 32 // the genesis digest of the group
	snapEventBytes  = 32 << 20
	snapMaxFile     = 48 << 20
	snapMaxPlain    = 96 << 20 // what the file may unpack to
	snapMaxEvents   = 200000
	snapSalt        = 16
	snapInviteTTL   = 7 * 24 * time.Hour
	snapInviteUses  = 10
	snapVersion     = 2
)

// snapshotDoc is what a snapshot holds.
type snapshotDoc struct {
	V      int      `json:"v"`
	Title  string   `json:"title"`
	Invite string   `json:"invite"`
	At     int64    `json:"at"` // unix s
	Events [][]byte `json:"events"`
}

func snapshotKey(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, chacha20poly1305.KeySize)
}

// sealSnapshot writes the doc sealed with the password, or, when the password is empty, with the
// group's key. The empty password is the explicit flag of "no password"; groupKey is its key.
func sealSnapshot(d *snapshotDoc, password string, groupKey []byte) ([]byte, error) {
	plain, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	if _, err := zw.Write(plain); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	salt := make([]byte, snapSalt)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	magic := snapMagic
	var key []byte
	var aad []byte
	if password == "" {
		if len(groupKey) != snapGroupKey {
			return nil, errors.New("app: a group file without a password needs the group's key")
		}
		magic = snapMagicNoPass
		key = argon2.IDKey(groupKey, salt, 3, 64*1024, 4, chacha20poly1305.KeySize)
		aad = append([]byte(magic), groupKey...)
	} else {
		key = snapshotKey(password, salt)
		aad = []byte(magic)
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := []byte(magic)
	if password == "" {
		out = append(out, groupKey...)
	}
	out = append(out, salt...)
	out = append(out, nonce...)
	return aead.Seal(out, nonce, zipped.Bytes(), aad), nil
}

func openSnapshot(raw []byte, password string) (*snapshotDoc, error) {
	noPass := bytes.HasPrefix(raw, []byte(snapMagicNoPass))
	if !noPass && !bytes.HasPrefix(raw, []byte(snapMagic)) {
		if bytes.HasPrefix(raw, []byte(snapMagicStem)) && len(raw) > len(snapMagic) && raw[len(snapMagic)-1] == '\n' {
			return nil, ErrSnapshotVersion // v1 or a later one: another format
		}
		return nil, ErrSnapshotFile
	}
	magic := snapMagic
	aad := []byte(magic)
	var groupKey []byte
	if noPass {
		magic = snapMagicNoPass
		if len(raw) < len(magic)+snapGroupKey {
			return nil, ErrSnapshotFile
		}
		groupKey = raw[len(magic) : len(magic)+snapGroupKey]
		aad = append([]byte(magic), groupKey...)
	}
	body := raw[len(magic)+len(groupKey):]
	if len(body) < snapSalt+chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
		return nil, ErrSnapshotFile
	}
	salt, nonce, sealed := body[:snapSalt], body[snapSalt:snapSalt+chacha20poly1305.NonceSizeX], body[snapSalt+chacha20poly1305.NonceSizeX:]
	var key []byte
	if noPass {
		key = argon2.IDKey(groupKey, salt, 3, 64*1024, 4, chacha20poly1305.KeySize)
	} else {
		key = snapshotKey(password, salt)
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, ErrSnapshotFile
	}
	zipped, err := aead.Open(nil, nonce, sealed, aad)
	if err != nil {
		return nil, ErrSnapshotFile
	}
	zr, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		return nil, ErrSnapshotFile
	}
	plain, err := io.ReadAll(io.LimitReader(zr, snapMaxPlain+1))
	if err != nil || len(plain) > snapMaxPlain {
		return nil, ErrSnapshotFile
	}
	var d snapshotDoc
	if json.Unmarshal(plain, &d) != nil || d.V != snapVersion || len(d.Events) > snapMaxEvents {
		return nil, ErrSnapshotFile
	}
	return &d, nil
}

// GroupSnapshotExport writes the group's snapshot to path, sealed with password. An empty password is
// the flag of "no password": the file is sealed with the group's key, and anyone who has it opens it.
// The export makes an invitation for the newcomers (a week, ten uses), so it needs the right to make one.
func (a *App) GroupSnapshotExport(ctx context.Context, id, path, password string) error {
	_, cv, c, r, err := a.grp(id)
	if err != nil {
		return err
	}
	if cv.Log().Closed(c) {
		return ErrGroupClosed // its invitations are closed with it
	}
	inv, err := a.GroupInviteCreate(ctx, id, InviteSpec{TTL: snapInviteTTL, Uses: snapInviteUses, Label: "snapshot", noWay: true})
	if errors.Is(err, ErrTooManyInvites) {
		// the ceiling is the panel's, not the group file's: the quick link the group already has
		// lets the newcomer in as well, and no new invitation is made
		if link, ok, qerr := a.GroupQuickLink(id); qerr == nil && ok {
			inv, err = GroupInvite{Link: link}, nil
		}
	}
	if err != nil {
		return err
	}
	// a file may have no password: its link carries no way to anybody (drafts/reach-card.md, T14)
	fileLink, err := a.cfg.Groups.withoutWay(inv.Link)
	if err != nil {
		return err
	}
	title, _ := groupAbout(cv, c, r)
	doc := &snapshotDoc{V: snapVersion, Title: title, Invite: fileLink, At: a.cfg.Clock.Now().Unix(),
		Events: cv.Log().ExportFile(c, snapEventBytes)}
	var groupKey []byte
	if password == "" {
		groupKey = r.Genesis.CanonicalHash()
	}
	sealed, err := sealSnapshot(doc, password, groupKey)
	if err != nil {
		return err
	}
	tmp := path + ".part"
	if err := os.WriteFile(tmp, sealed, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// GroupSnapshotImport opens a snapshot: it joins the group by the invitation inside and takes the
// signed events in as history. It returns the group and how many events were new.
func (a *App) GroupSnapshotImport(ctx context.Context, path, password string) (GroupInfo, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return GroupInfo{}, 0, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, snapMaxFile+1))
	if err != nil {
		return GroupInfo{}, 0, err
	}
	if len(raw) > snapMaxFile {
		return GroupInfo{}, 0, ErrSnapshotFile
	}
	doc, err := openSnapshot(raw, password)
	if err != nil {
		return GroupInfo{}, 0, err
	}
	if strings.TrimSpace(doc.Invite) == "" {
		return GroupInfo{}, 0, ErrSnapshotFile
	}
	g, err := a.JoinGroup(ctx, doc.Invite)
	if err != nil {
		return GroupInfo{}, 0, err
	}
	_, cv, err := a.groupEnv()
	if err != nil {
		return g, 0, err
	}
	c := convlog.Group(g.ID)
	if err := cv.Log().Open(c); err != nil {
		return g, 0, err
	}
	n := cv.Log().ImportHistory(c, doc.Events)
	if info, err := a.GroupInfoOf(g.ID); err == nil {
		g = info
	}
	return g, n, nil
}
