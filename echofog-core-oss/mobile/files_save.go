package mobile

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/echofog/echofog-core/pkg/filerisk"
)

// To save a received file where the user chooses, the host asks where it lies and copies it by itself. The page
// can neither call the command nor see the answer: a path is the host's, and no refusal names one.

var errNoSuchFile = errors.New("Файла нет на устройстве")

// filePath tells the host the place of the finished transfer id: a plain file of the folder of received files, with
// no link on the way, and whether its kind may run code.
func filePath(_ context.Context, i *instance, raw []byte) (any, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	if a.ID == "" || i.files == "" || i.msgs == nil {
		return nil, errNoSuchFile
	}
	t, err := i.msgs.GetFileTransfer(a.ID)
	if err != nil {
		return nil, errNoSuchFile
	}
	path, err := placeOf(i.files, t)
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": path, "name": t.Name, "risky": filerisk.IsRisky(t.Name)}, nil
}

// placeOf is the place of the received file of t under files: a finished transfer whose file is a plain file right
// in that folder, with no link on the way.
func placeOf(files string, t dto.FileTransferDTO) (string, error) {
	if files == "" || t.State != "done" || t.Cleared || t.Path == "" || !filepath.IsAbs(t.Path) {
		return "", errNoSuchFile
	}
	if filepath.Dir(t.Path) != filepath.Clean(files) {
		return "", errNoSuchFile
	}
	if st, err := os.Lstat(files); err != nil || !st.IsDir() {
		return "", errNoSuchFile
	}
	if st, err := os.Lstat(t.Path); err != nil || !st.Mode().IsRegular() {
		return "", errNoSuchFile
	}
	return t.Path, nil
}
