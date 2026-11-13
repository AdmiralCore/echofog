package main

import (
	"encoding/base64"
	"errors"
	"os"
	"strings"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// The sharing card of the VPN screen (EXIT-SHARE-1): the link of this computer's exit, a new link in
// place of a revoked one, and the QR code saved as a PNG.

// exitQRMax bounds what the interface may hand to SaveExitQR: a 320 px QR code is a few kilobytes.
const exitQRMax = 4 << 20

// GetExitLink returns the link to the running exit: what the copy button puts on the clipboard.
func (a *App) GetExitLink() (api.ExitLinkDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.ExitLinkDTO{}, errNodeNotStarted
	}
	return nodeAPI.GetExitLink()
}

// SharingNewLink closes the open access and reissues the exit card: the old link stops being handed
// out. The sharing stays on, and the owner opens a new window for the new link.
func (a *App) SharingNewLink() (api.ExitLinkDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.ExitLinkDTO{}, errNodeNotStarted
	}
	return nodeAPI.SharingNewLink()
}

// SaveExitQR asks where to save the QR code of the exit link and writes the PNG there. "" without an
// error: the user closed the dialog.
func (a *App) SaveExitQR(suggestedName, pngBase64 string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pngBase64))
	if err != nil || len(raw) == 0 || len(raw) > exitQRMax {
		return "", errors.New("the QR image is not a PNG")
	}
	name := strings.TrimSpace(suggestedName)
	if name == "" {
		name = "echofog-exit.png"
	}
	if !strings.HasSuffix(strings.ToLower(name), ".png") {
		name += ".png"
	}
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	path, err := runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{
		DefaultFilename: name,
		Filters:         []runtime.FileFilter{{DisplayName: "PNG (*.png)", Pattern: "*.png"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	return path, os.WriteFile(path, raw, 0o600)
}
