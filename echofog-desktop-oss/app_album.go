package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// PickFiles lets the user choose files for a chat ("dm" with a contact's public key, "group" with a group's ID) and
// answers a ticket for each (SEC-WV-1, app_filetickets.go). Nil without error: the dialog was closed.
func (a *App) PickFiles(kind, id string) ([]PickedFile, error) {
	if (kind != "dm" && kind != "group") || id == "" {
		return nil, errors.New("choose a chat first")
	}
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	paths, err := runtime.OpenMultipleFilesDialog(ctx, runtime.OpenDialogOptions{Title: "Send files"})
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	if len(paths) > maxDroppedFiles {
		return nil, fmt.Errorf("choose at most %d files at once", maxDroppedFiles)
	}
	out := make([]PickedFile, 0, len(paths))
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			return nil, errors.New("a chosen file cannot be read")
		}
		out = append(out, PickedFile{Token: a.files.issue(dropTarget(kind, id), p), Name: filepath.Base(p), Size: fi.Size()})
	}
	return out, nil
}

// SendPickedAlbum sends 2 to 10 chosen pictures or videos (by their tickets) as one album with one caption: to a
// contact ("dm" with a public key) or to a group ("group" with its ID, in a channel or a thread).
func (a *App) SendPickedAlbum(kind, id, channel, thread string, tokens []string, caption string) error {
	if kind != "dm" && kind != "group" {
		return errors.New("choose a chat first")
	}
	if len(tokens) > maxDroppedFiles {
		return errFileTicket
	}
	paths := make([]string, 0, len(tokens))
	for _, token := range tokens {
		p, err := a.files.take(dropTarget(kind, id), token)
		if err != nil {
			return err
		}
		paths = append(paths, p)
	}
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	if kind == "dm" {
		return n.SendAlbum(id, paths, caption)
	}
	return n.SendGroupAlbum(id, channel, thread, paths, caption)
}

// maxViewPicture is the largest picture the window is given to draw.
const maxViewPicture = 24 << 20

// viewTypes are the pictures the window draws, by content: no SVG, which can carry script.
var viewTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/bmp": true}

// TransferPicture is a received (or sent) picture as a data URL for the window; the window names a transfer, never
// a path.
func (a *App) TransferPicture(id string) (string, error) {
	n := a.getAPI()
	if n == nil {
		return "", errNodeNotStarted
	}
	path, err := n.FileTransferPath(id)
	if err != nil {
		return "", err
	}
	return pictureDataURL(path)
}

var errNotPicture = errors.New("this file cannot be shown as a picture")

// pictureDataURL reads a picture file as a data URL; anything that is not a picture by its content is refused.
func pictureDataURL(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errNotPicture
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxViewPicture+1))
	if err != nil || len(b) > maxViewPicture {
		return "", errNotPicture
	}
	kind := http.DetectContentType(b)
	if !viewTypes[kind] {
		return "", errNotPicture
	}
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(b), nil
}
