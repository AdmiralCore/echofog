package mobile

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/filerisk"
)

// To send a file the host copies what the user chose to data_dir/outbox/<random>/<name> and names the copy by
// the command file_send. The page can neither call it nor name a file.

// errOutbox never names a path.
var errOutbox = errors.New("Файл не удалось подготовить к отправке")

var outboxFolder = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// outboxFile is the copy named by rel, "folder/name" under the outbox: a plain file, with no link anywhere on the
// way, under a clean name (the file is renamed when it had another one).
func (i *instance) outboxFile(rel string) (string, error) {
	folder, name, ok := strings.Cut(rel, "/")
	if !ok || !outboxFolder.MatchString(folder) || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", errOutbox
	}
	dir := filepath.Join(i.outbox, folder)
	for _, d := range []string{i.outbox, dir} {
		if st, err := os.Lstat(d); err != nil || !st.IsDir() {
			return "", errOutbox
		}
	}
	path := filepath.Join(dir, name)
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
		return "", errOutbox
	}
	if clean := filerisk.CleanName(name); clean != name {
		to := filepath.Join(dir, clean)
		if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) || os.Rename(path, to) != nil {
			return "", errOutbox
		}
		path = to
	}
	return path, nil
}

// fileSend offers a copy in the outbox to a contact, or posts it in a space. It is the host's command (a call with
// a JSON object): the chat is the one the user chose the file for.
func fileSend(_ context.Context, i *instance, raw []byte) (any, error) {
	var a struct {
		Contact string `json:"contact"`
		Group   string `json:"group"`
		Channel string `json:"channel"`
		Thread  string `json:"thread"`
		File    string `json:"file"`
	}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	if (a.Contact == "") == (a.Group == "") {
		return nil, errors.New("mobile: file_send names a contact or a space")
	}
	path, err := i.outboxFile(a.File)
	if err != nil {
		return nil, err
	}
	if a.Group != "" {
		m, err := i.msgs.SendGroupFile(a.Group, a.Channel, a.Thread, path)
		if err != nil {
			return nil, err
		}
		return m, nil
	}
	t, err := i.msgs.SendFile(a.Contact, path)
	if err != nil {
		return nil, err
	}
	return phoneTransfer(t), nil
}

// maxAlbumFiles is the most copies one album takes (the same as the computer's, app.MaxAlbum).
const maxAlbumFiles = app.MaxAlbum

// albumSend sends copies in the outbox as one album with one caption to a contact, or posts it in a space. Like
// file_send it is the host's command: the page names the chat and the caption, the host names the copies, and
// every one must be a plain file of the outbox.
func albumSend(_ context.Context, i *instance, raw []byte) (any, error) {
	var a struct {
		Contact string   `json:"contact"`
		Group   string   `json:"group"`
		Channel string   `json:"channel"`
		Thread  string   `json:"thread"`
		Files   []string `json:"files"`
		Caption string   `json:"caption"`
	}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	if (a.Contact == "") == (a.Group == "") {
		return nil, errors.New("mobile: album_send names a contact or a space")
	}
	if len(a.Files) == 0 || len(a.Files) > maxAlbumFiles {
		return nil, errors.New("Альбом: от 2 до 10 файлов")
	}
	paths := make([]string, 0, len(a.Files))
	for _, rel := range a.Files {
		path, err := i.outboxFile(rel)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	if a.Group != "" {
		return nil, i.msgs.SendGroupAlbum(a.Group, a.Channel, a.Thread, paths, a.Caption)
	}
	return nil, i.msgs.SendAlbum(a.Contact, paths, a.Caption)
}
