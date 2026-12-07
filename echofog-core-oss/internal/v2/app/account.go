package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/echofog/echofog-core/internal/v2/convsync"
	"golang.org/x/crypto/chacha20poly1305"
)

// A copy of the account (ACCOUNT-EXPORT-1): what the recovery phrase does not bring back. The phrase gives the
// identity; this file gives the contacts with their names, the profile, the notification choices and, for each
// space, a way to come back in. It holds no key of the identity, no message and no file. One sealed file:
//
//	"FOGACC1\n" | salt (16) | nonce (24) | XChaCha20-Poly1305(gzip(JSON)), key = Argon2id(password, salt), AAD = magic
//
// The password is required. A wrong password, a file that is not a copy, and a damaged one give the same answer
// (ErrAccountFile), so nothing tells what the file holds. The copy names its account inside (sealed): it is taken only
// by the account it came from (ErrAccountOther).

var (
	// ErrAccountFile reports a file that is not a copy of an account, a wrong password, or a damaged file.
	ErrAccountFile = errors.New("app: not an account copy, or the password is wrong")
	// ErrAccountOther reports a copy of another account: the phrase of this profile is not the one it was made with.
	ErrAccountOther = errors.New("app: the copy belongs to another account")
	// ErrAccountPassword reports an empty password: the copy is never written without one.
	ErrAccountPassword = errors.New("app: a copy of the account needs a password")
)

const (
	accMagic     = "FOGACC1\n"
	accMaxFile   = 16 << 20
	accMaxPlain  = 64 << 20
	accMaxSpaces = 2000
	accVersion   = 1
	accInviteUse = 2 // the owner's own restoring and one spare
)

type accountDoc struct {
	V       int                 `json:"v"`
	Account string              `json:"account"` // hex node of the account the copy belongs to
	At      int64               `json:"at"`
	Name    string              `json:"name,omitempty"`
	Avatar  []byte              `json:"avatar,omitempty"`
	Contact []accountContact    `json:"contacts,omitempty"`
	Spaces  []AccountSpace      `json:"spaces,omitempty"`
	Rules   []convsync.PrefRule `json:"rules,omitempty"`
}

type accountContact struct {
	Node   string `json:"n"`
	Device string `json:"d,omitempty"`
	Alias  string `json:"a"`
	Added  int64  `json:"t,omitempty"`
}

// AccountSpace is a space of the copy with the way back in; Invite is empty when this device could not make one.
type AccountSpace struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Invite string `json:"invite,omitempty"`
}

// AccountImport is what a copy brought back. Spaces are those still to be joined: RejoinSpaces does that.
type AccountImport struct {
	Contacts int
	Rules    int
	Profile  bool
	Spaces   []AccountSpace
}

func sealAccount(d *accountDoc, password string) ([]byte, error) {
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
	aead, err := chacha20poly1305.NewX(snapshotKey(password, salt))
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte(accMagic), salt...)
	out = append(out, nonce...)
	return aead.Seal(out, nonce, zipped.Bytes(), []byte(accMagic)), nil
}

func openAccount(raw []byte, password string) (*accountDoc, error) {
	head := len(accMagic) + snapSalt + chacha20poly1305.NonceSizeX
	if password == "" || len(raw) < head+chacha20poly1305.Overhead || !bytes.HasPrefix(raw, []byte(accMagic)) {
		return nil, ErrAccountFile
	}
	salt := raw[len(accMagic) : len(accMagic)+snapSalt]
	nonce := raw[len(accMagic)+snapSalt : head]
	aead, err := chacha20poly1305.NewX(snapshotKey(password, salt))
	if err != nil {
		return nil, ErrAccountFile
	}
	zipped, err := aead.Open(nil, nonce, raw[head:], []byte(accMagic))
	if err != nil {
		return nil, ErrAccountFile
	}
	zr, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		return nil, ErrAccountFile
	}
	plain, err := io.ReadAll(io.LimitReader(zr, accMaxPlain+1))
	if err != nil || len(plain) > accMaxPlain {
		return nil, ErrAccountFile
	}
	var d accountDoc
	if json.Unmarshal(plain, &d) != nil || d.V != accVersion || len(d.Spaces) > accMaxSpaces {
		return nil, ErrAccountFile
	}
	return &d, nil
}

func (a *App) selfHex() string { return hex.EncodeToString(a.cfg.Self[:]) }

// ExportAccount writes a copy of this account to path, sealed with password.
func (a *App) ExportAccount(ctx context.Context, path, password string) error {
	if utf8.RuneCountInString(password) < MinAccountPassword || strings.TrimSpace(password) == "" {
		return ErrAccountPassword
	}
	doc, err := a.accountDocument(ctx)
	if err != nil {
		return err
	}
	sealed, err := sealAccount(doc, password)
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

// accountInviteLeft is how long an invitation of a copy must still hold to be put into a new copy.
const accountInviteLeft = 30 * 24 * time.Hour

// MinAccountPassword is the fewest characters of the password of a copy: the core holds the line, whatever the window does.
const MinAccountPassword = 10

// accountDocument collects what a copy of the account holds.
func (a *App) accountDocument(ctx context.Context) (*accountDoc, error) {
	doc := &accountDoc{V: accVersion, Account: a.selfHex(), At: a.cfg.Clock.Now().Unix()}
	own := a.ownProfile()
	doc.Name, doc.Avatar = own.Name, own.Avatar
	cs, err := a.Contacts()
	if err != nil {
		return nil, err
	}
	for _, c := range cs {
		doc.Contact = append(doc.Contact, accountContact{Node: c.Node, Device: c.Device, Alias: c.Alias, Added: c.Added.Unix()})
	}
	if a.cfg.Prefs != nil {
		doc.Rules = a.cfg.Prefs.ExportRules()
	}
	if a.cfg.Groups != nil {
		gs, err := a.Groups()
		if err != nil && !errors.Is(err, ErrChatOff) {
			return nil, err
		}
		for _, g := range gs {
			if g.Pending {
				continue
			}
			sp := AccountSpace{ID: g.ID, Title: g.Title}
			if link, err := a.accountInvite(ctx, g.ID); err == nil {
				sp.Invite = link
			}
			doc.Spaces = append(doc.Spaces, sp)
		}
	}
	return doc, nil
}

// accountInvite is the way back into a space: the invitation the earlier copies hold, or one of the longest term, as a
// group file makes one (made only when none is in force), or the space's quick link when no more invitations may be made.
func (a *App) accountInvite(ctx context.Context, id string) (string, error) {
	now := a.cfg.Clock.Now().Unix()
	if list, err := a.GroupInvites(id); err == nil {
		for _, i := range list {
			if i.Label == "account" && !i.Revoked && i.Link != "" && i.Exp-now > int64(accountInviteLeft/time.Second) && (i.Uses == 0 || i.Used < i.Uses) {
				return a.cfg.Groups.withoutWay(i.Link)
			}
		}
	}
	inv, err := a.GroupInviteCreate(ctx, id, InviteSpec{TTL: inviteMax, Uses: accInviteUse, Label: "account", noWay: true})
	if errors.Is(err, ErrTooManyInvites) {
		if link, ok, qerr := a.GroupQuickLink(id); qerr == nil && ok {
			return a.cfg.Groups.withoutWay(link)
		}
	}
	if err != nil {
		return "", err
	}
	return a.cfg.Groups.withoutWay(inv.Link)
}

// ImportAccountFile takes a copy in: the contacts (those not there yet, under their names), the profile (when this one
// has no name), the notification choices. It does not join the spaces: they are in the result, for RejoinSpaces.
func (a *App) ImportAccountFile(ctx context.Context, path, password string) (AccountImport, error) {
	var res AccountImport
	f, err := os.Open(path)
	if err != nil {
		return res, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, accMaxFile+1))
	if err != nil {
		return res, err
	}
	if len(raw) > accMaxFile {
		return res, ErrAccountFile
	}
	doc, err := openAccount(raw, password)
	if err != nil {
		return res, err
	}
	return a.applyAccount(ctx, doc)
}

// applyAccount takes what a copy holds into this account; a copy of another account is refused.
func (a *App) applyAccount(ctx context.Context, doc *accountDoc) (AccountImport, error) {
	var res AccountImport
	if !strings.EqualFold(doc.Account, a.selfHex()) {
		return res, ErrAccountOther
	}
	for _, c := range doc.Contact {
		if a.restoreContact(c) {
			res.Contacts++
		}
	}
	if doc.Name != "" && a.ownProfile().Name == "" {
		if a.SetOwnProfile(ctx, doc.Name, doc.Avatar) == nil {
			res.Profile = true
		}
	}
	if a.cfg.Prefs != nil {
		res.Rules = a.cfg.Prefs.ImportRules(doc.Rules)
	}
	for _, s := range doc.Spaces {
		if s.ID != "" && s.Invite != "" {
			res.Spaces = append(res.Spaces, s)
		}
	}
	return res, nil
}

// restoreContact adds a contact of the copy unless it is there, blocked, this account, or not well formed.
func (a *App) restoreContact(c accountContact) bool {
	node := strings.ToLower(c.Node)
	if len(node) != 64 || node == a.selfHex() {
		return false
	}
	if _, err := hex.DecodeString(node); err != nil {
		return false
	}
	if c.Device != "" {
		if d, err := hex.DecodeString(c.Device); err != nil || len(d) != 32 {
			return false
		}
	}
	alias, err := cleanAlias(c.Alias)
	if err != nil {
		alias = defaultAlias(node)
	}
	a.cmu.Lock()
	defer a.cmu.Unlock()
	if _, err := a.loadContact(node); err == nil || errors.Is(err, ErrBlocked) {
		return false // already a contact, or one the user blocked
	}
	if full, err := a.full(); err != nil || full {
		return false
	}
	added := c.Added
	if added <= 0 {
		added = a.cfg.Clock.Now().Unix()
	}
	return a.saveContact(node, contactRec{Device: strings.ToLower(c.Device), Alias: alias, Added: added}) == nil
}

// RejoinSpaces joins the spaces of a copy by their invitations, the ones this account is not in. It returns how many were
// joined and how many could not be (an invitation that ran out, a space closed). Doing it again joins nobody twice.
func (a *App) RejoinSpaces(ctx context.Context, spaces []AccountSpace) (joined, failed int) {
	have := map[string]bool{}
	if gs, err := a.Groups(); err == nil {
		for _, g := range gs {
			have[g.ID] = true
		}
	}
	for _, s := range spaces {
		if ctx.Err() != nil {
			failed++
			continue
		}
		if have[s.ID] {
			continue
		}
		if _, err := a.JoinGroup(ctx, s.Invite); err != nil {
			failed++
			continue
		}
		joined++
	}
	return joined, failed
}

// ImportAccount takes a copy in and rejoins its spaces in the background, the way the newcomer's first start does.
func (a *App) ImportAccount(ctx context.Context, path, password string) (AccountImport, error) {
	res, err := a.ImportAccountFile(ctx, path, password)
	if err != nil {
		return res, err
	}
	if len(res.Spaces) > 0 {
		go func(sp []AccountSpace) {
			bg, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			a.RejoinSpaces(bg, sp)
		}(res.Spaces)
	}
	return res, nil
}

// accountInvitesOf lists the invitations of copies of this account that are in force in one space.
func (a *App) accountInvitesOf(id string) []GroupInvite {
	list, err := a.GroupInvites(id)
	if err != nil {
		return nil
	}
	now := a.cfg.Clock.Now().Unix()
	var out []GroupInvite
	for _, i := range list {
		// a link is given for the invitations of this account alone: those of others are theirs to end
		if i.Link != "" && i.Label == "account" && !i.Revoked && i.Exp > now && (i.Uses == 0 || i.Used < i.Uses) {
			out = append(out, i)
		}
	}
	return out
}

// AccountInvites counts the invitations that copies of the account hold: those made for the spaces with the note
// "account" that are still in force.
func (a *App) AccountInvites() (int, error) {
	if a.cfg.Groups == nil {
		return 0, nil
	}
	gs, err := a.Groups()
	if err != nil {
		if errors.Is(err, ErrChatOff) {
			return 0, nil
		}
		return 0, err
	}
	n := 0
	for _, g := range gs {
		if !g.Pending {
			n += len(a.accountInvitesOf(g.ID))
		}
	}
	return n, nil
}

// RevokeAccountInvites ends every invitation that copies of the account hold and tells how many it ended: a copy that
// was lost no longer opens a way back into the spaces.
func (a *App) RevokeAccountInvites(ctx context.Context) (int, error) {
	if a.cfg.Groups == nil {
		return 0, nil
	}
	gs, err := a.Groups()
	if err != nil {
		if errors.Is(err, ErrChatOff) {
			return 0, nil
		}
		return 0, err
	}
	n := 0
	var failed error // one space that refuses does not leave the others open
	for _, g := range gs {
		if g.Pending {
			continue
		}
		for _, i := range a.accountInvitesOf(g.ID) {
			if err := a.GroupInviteRevoke(ctx, g.ID, i.Nonce); err != nil {
				failed = errors.Join(failed, err)
				continue
			}
			n++
		}
	}
	return n, failed
}

// ImportAccountPlain is ImportAccount for a copy that came in memory (a device link): no file, no password.
func (a *App) ImportAccountPlain(ctx context.Context, raw []byte) (AccountImport, error) {
	res, err := a.ApplyAccountCopyPlain(ctx, raw)
	if err != nil {
		return res, err
	}
	if len(res.Spaces) > 0 {
		go func(sp []AccountSpace) {
			bg, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			a.RejoinSpaces(bg, sp)
		}(res.Spaces)
	}
	return res, nil
}

// AccountCopyPlain is a copy of the account as bytes in memory, not sealed: it goes only through the sealed channel of
// a device link (LINK), never to a file.
func (a *App) AccountCopyPlain(ctx context.Context) ([]byte, error) {
	doc, err := a.accountDocument(ctx)
	if err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

// ApplyAccountCopyPlain takes a copy made by AccountCopyPlain in, as ImportAccountFile does a file.
func (a *App) ApplyAccountCopyPlain(ctx context.Context, raw []byte) (AccountImport, error) {
	var doc accountDoc
	if len(raw) > accMaxPlain || json.Unmarshal(raw, &doc) != nil || doc.V != accVersion || len(doc.Spaces) > accMaxSpaces {
		return AccountImport{}, ErrAccountFile
	}
	return a.applyAccount(ctx, &doc)
}
