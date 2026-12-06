package main

import (
	"strings"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// The copy of the account (ACCOUNT-EXPORT-1): contacts, profile, choices of notification and the ways back into spaces,
// in one file under a password. The phrase brings back the identity; the copy brings back the rest.

const accountCopyExt = ".fogacc"

// AccountCopySave asks where to keep the copy and writes it there, sealed with password; it returns the path ("" when
// the dialog was cancelled).
func (a *App) AccountCopySave(password string) (string, error) {
	n := a.getAPI()
	if n == nil {
		return "", errNodeNotStarted
	}
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	path, err := runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{
		Title:           "Save a copy of the account",
		DefaultFilename: "echofog-account" + accountCopyExt,
		Filters:         []runtime.FileFilter{{DisplayName: "EchoFog account copy (*" + accountCopyExt + ")", Pattern: "*" + accountCopyExt}},
	})
	if err != nil || path == "" {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(path), accountCopyExt) {
		path += accountCopyExt
	}
	return path, n.AccountExport(path, password)
}

// AccountCopyPick asks for a copy of an account to open; "" when the dialog was cancelled.
func (a *App) AccountCopyPick() (string, error) {
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	return runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{
		Title:   "Open a copy of the account",
		Filters: []runtime.FileFilter{{DisplayName: "EchoFog account copy (*" + accountCopyExt + ")", Pattern: "*" + accountCopyExt}},
	})
}

// AccountCopyOpen takes a copy in; its spaces are joined in the background.
func (a *App) AccountCopyOpen(path, password string) (api.AccountImportInfo, error) {
	n := a.getAPI()
	if n == nil {
		return api.AccountImportInfo{}, errNodeNotStarted
	}
	return n.AccountImport(path, password)
}
