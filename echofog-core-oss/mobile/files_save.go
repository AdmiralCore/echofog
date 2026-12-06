package mobile

import (
	"context"
	"errors"
	"os"
	"path/filepath"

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
	if err != nil || t.State != "done" || t.Cleared || t.Path == "" {
		return nil, errNoSuchFile
	}
	if filepath.Dir(t.Path) != i.files || filepath.Base(t.Path) == "." {
		return nil, errNoSuchFile
	}
	for _, p := range []string{i.files, t.Path} {
		if st, err := os.Lstat(p); err != nil || (p == i.files && !st.IsDir()) || (p != i.files && !st.Mode().IsRegular()) {
			return nil, errNoSuchFile
		}
	}
	return map[string]any{"path": t.Path, "name": t.Name, "risky": filerisk.IsRisky(t.Name)}, nil
}
