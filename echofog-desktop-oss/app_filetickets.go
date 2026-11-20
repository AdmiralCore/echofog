package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/echofog/echofog-core/pkg/dto"
)

// SEC-WV-1. Every method of App is bound to the window, so a method that sends "the file at this path" lets any script
// in the window send any file on the disk to a contact. The window therefore never names a path: a file to send is one
// the user chose in a dialog Go opened (PickAndSendFile, PickAndSendGroupFile), or one the user dropped on the window
// and then confirmed in a native dialog that shows the full path (OfferDroppedFiles). For a drop Go hands the window a
// one-time number per file (a ticket) that lives a few minutes; the window sends by ticket. A drop needs the native
// yes because Wails 2.11 takes a "drop" message from the page itself (`DD:x:y:<paths>` goes to the same dispatcher as
// a real drop), so a path that arrives as dropped proves nothing on its own.

var errFileTicket = errors.New("this file was not chosen in this window, or the choice has expired")

const (
	fileTicketTTL   = 5 * time.Minute
	maxDroppedFiles = 20
)

// PickedFile is what the window learns about a file chosen for sending: the ticket, the name and the size, not the path.
type PickedFile struct {
	Token string `json:"token"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
}

type fileTicket struct {
	target string // the chat the user confirmed: "dm:<public key>" or "group:<group ID>"
	path   string
	until  time.Time
}

// fileTickets maps one-time numbers to the paths they stand for.
type fileTickets struct {
	mu  sync.Mutex
	m   map[string]fileTicket
	now func() time.Time
}

func newFileTickets() *fileTickets {
	return &fileTickets{m: map[string]fileTicket{}, now: time.Now}
}

// issue keeps path for the chat target under a fresh random number (128 bits, hex) for fileTicketTTL.
func (t *fileTickets) issue(target, path string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on supported systems
	}
	n := hex.EncodeToString(b[:])
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for k, v := range t.m { // drop the expired ones: the table stays small
		if now.After(v.until) {
			delete(t.m, k)
		}
	}
	t.m[n] = fileTicket{target: target, path: path, until: now.Add(fileTicketTTL)}
	return n
}

// take spends a ticket: it answers once, only for the chat it was issued for, and never after its time.
func (t *fileTickets) take(target, token string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.m[token]
	if !ok {
		return "", errFileTicket
	}
	delete(t.m, token)
	if v.target != target || t.now().After(v.until) {
		return "", errFileTicket
	}
	return v.path, nil
}

// SendPickedFile offers a chosen file (by its ticket) to the contact with this public key.
func (a *App) SendPickedFile(pubKey, token string) (dto.FileTransferDTO, error) {
	path, err := a.files.take(dropTarget("dm", pubKey), token)
	if err != nil {
		return dto.FileTransferDTO{}, err
	}
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return dto.FileTransferDTO{}, errNodeNotStarted
	}
	return nodeAPI.SendFile(pubKey, path)
}

// SendPickedGroupFile posts a chosen file (by its ticket) in the group, like PickAndSendGroupFile.
func (a *App) SendPickedGroupFile(groupID, channel, thread, token string) (api.GroupMessageDTO, error) {
	path, err := a.files.take(dropTarget("group", groupID), token)
	if err != nil {
		return api.GroupMessageDTO{}, err
	}
	n := a.getAPI()
	if n == nil {
		return api.GroupMessageDTO{}, errNodeNotStarted
	}
	return n.SendGroupFile(groupID, channel, thread, path)
}

// OfferDroppedFiles turns files dropped on a chat into tickets after the user confirms, in a native dialog that names
// the chat ("dm" with a contact's public key, "group" with a group's ID) and each full path. The tickets are good for
// that chat only. Folders, missing files and relative paths are left out; a drop of more than maxDroppedFiles is
// refused. A no answers an error and no tickets.
func (a *App) OfferDroppedFiles(kind, id string, paths []string) ([]PickedFile, error) {
	if (kind != "dm" && kind != "group") || id == "" {
		return nil, errors.New("drop files on a chat")
	}
	if len(paths) > maxDroppedFiles {
		return nil, fmt.Errorf("drop at most %d files at once", maxDroppedFiles)
	}
	type found struct {
		path string
		size int64
	}
	var files []found
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			continue
		}
		p = filepath.Clean(p)
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		files = append(files, found{p, fi.Size()})
	}
	if len(files) == 0 {
		return nil, errors.New("nothing to send: drop files, not folders")
	}
	var list strings.Builder
	for _, f := range files {
		list.WriteString("\n")
		list.WriteString(f.path)
	}
	if err := a.confirmNative("Send files", "Send to "+a.chatLabel(kind, id)+":"+list.String()); err != nil {
		return nil, err
	}
	out := make([]PickedFile, 0, len(files))
	for _, f := range files {
		out = append(out, PickedFile{Token: a.files.issue(dropTarget(kind, id), f.path), Name: filepath.Base(f.path), Size: f.size})
	}
	return out, nil
}

// dropTarget names the chat a ticket is for.
func dropTarget(kind, id string) string { return kind + ":" + id }

// chatLabel is how the native dialog names a chat: the contact's name or the group's title, with the key or ID, which
// the window cannot dress up as another chat's.
func (a *App) chatLabel(kind, id string) string {
	name := ""
	if n := a.getAPI(); n != nil {
		if kind == "dm" {
			if cs, err := n.GetContacts(); err == nil {
				for _, c := range cs {
					if strings.EqualFold(c.PubKey, id) {
						name = c.Alias
					}
				}
			}
		} else if gs, err := n.ListGroups(); err == nil {
			for _, g := range gs {
				if g.ID == id {
					name = g.Title
				}
			}
		}
	}
	what := "contact"
	if kind == "group" {
		what = "group"
	}
	if name == "" {
		return what + " " + id
	}
	return what + " \"" + name + "\" (" + id + ")"
}
