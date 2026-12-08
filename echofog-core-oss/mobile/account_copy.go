package mobile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// The copy of the account on the phone (ACCOUNT-EXPORT-PHONE-1). The host asks for the file (account_export), lets the
// user keep it where they choose, and deletes it; a chosen file comes back as a copy in the outbox, which the page names
// to AccountCopyOpen and which the core takes only from there.

// accountExport puts a copy of the account in a file of its own in the export folder and tells the host where it is. The
// password comes from the page's call and goes into the core only.
func accountExport(_ context.Context, i *instance, raw []byte) (any, error) {
	var a struct {
		Password string `json:"password"`
	}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	dir := i.exportDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// an earlier copy that was not collected is not kept beside the new one
	if old, _ := filepath.Glob(filepath.Join(dir, "echofog-account-*.fogacc")); len(old) > 0 {
		for _, p := range old {
			_ = os.Remove(p)
		}
	}
	name := fmt.Sprintf("echofog-account-%s.fogacc", time.Now().Format("2006-01-02-150405"))
	path := filepath.Join(dir, name)
	if err := i.msgs.AccountExport(path, a.Password); err != nil {
		return nil, err
	}
	return map[string]any{"path": path, "name": name, "risky": false}, nil
}

// accountCopyOpen takes the copy the host made in the outbox (rel is "folder/name"): it is read and removed whatever the
// answer, except for a refusal of the password, which leaves it for another try.
func (i *instance) accountCopyOpen(rel, password string) (v2api.AccountImportInfo, error) {
	path, err := i.outboxFile(rel)
	if err != nil {
		return v2api.AccountImportInfo{}, err
	}
	info, err := i.msgs.AccountImport(path, password)
	if err != nil && strings.Contains(err.Error(), "пароль неверный") {
		return v2api.AccountImportInfo{}, err
	}
	_ = os.Remove(path)
	_ = os.Remove(filepath.Dir(path))
	return info, err
}

// ApplyLinkedCopy takes in the copy of the account that the main device sent with a device link (in memory, no file, no
// password), once the node of the linked profile runs; it returns how many contacts came. Spaces are joined in the background.
func ApplyLinkedCopy(plain []byte) (int, error) {
	mu.Lock()
	i := cur
	mu.Unlock()
	if i == nil || i.app == nil {
		return 0, errors.New("mobile: no node runs")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := i.app.ImportAccountPlain(ctx, plain)
	return res.Contacts, err
}
