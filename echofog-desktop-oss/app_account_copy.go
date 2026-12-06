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

// accountCopyTarget is what a ticket for a copy to open is issued for: it opens no other file than the one chosen in
// the dialog of the host.
const accountCopyTarget = "account:copy"

// AccountCopyPick asks for a copy of an account to open in a dialog of the host and returns a one-time ticket for the
// file, not its path ("" when the dialog was cancelled).
func (a *App) AccountCopyPick() (string, error) {
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	path, err := runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{
		Title:   "Open a copy of the account",
		Filters: []runtime.FileFilter{{DisplayName: "EchoFog account copy (*" + accountCopyExt + ")", Pattern: "*" + accountCopyExt}},
	})
	if err != nil || path == "" {
		return "", err
	}
	return a.files.issue(accountCopyTarget, path), nil
}

// AccountCopyOpen takes in the copy a ticket of AccountCopyPick stands for; its spaces are joined in the background. A
// path of the page, or a ticket of any other kind, opens nothing.
func (a *App) AccountCopyOpen(ticket, password string) (api.AccountImportInfo, error) {
	path, err := a.files.take(accountCopyTarget, ticket)
	if err != nil {
		return api.AccountImportInfo{}, err
	}
	n := a.getAPI()
	if n == nil {
		return api.AccountImportInfo{}, errNodeNotStarted
	}
	return n.AccountImport(path, password)
}

// AccountInvites counts the invitations that copies of the account hold in the spaces.
func (a *App) AccountInvites() (int, error) {
	n := a.getAPI()
	if n == nil {
		return 0, errNodeNotStarted
	}
	return n.AccountInvites()
}

// AccountInvitesRevoke ends all of them and tells how many it ended.
func (a *App) AccountInvitesRevoke() (int, error) {
	n := a.getAPI()
	if n == nil {
		return 0, errNodeNotStarted
	}
	return n.AccountInvitesRevoke()
}
