package main

import (
	"strings"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// The pixel wall of a group (MSG-FUN-2): a shared canvas, one pixel per interval per member. Every call goes
// to the node; the wall exists only at protocol 2.

// PixelWall is the wall of a group.
func (a *App) PixelWall(groupID string) (api.PixelWallDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.PixelWallDTO{}, errNodeNotStarted
	}
	return n.PixelWall(groupID)
}

// PixelPlace places a pixel.
func (a *App) PixelPlace(groupID string, x, y, color int) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.PixelPlace(groupID, x, y, color)
}

// PixelSetup sets the wall up (who manages the group's channels).
func (a *App) PixelSetup(groupID string, enabled bool, width, height, intervalSecs int) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.PixelSetup(groupID, enabled, width, height, intervalSecs)
}

// PixelClear takes back every pixel of one member (node ID); it needs the right to moderate.
func (a *App) PixelClear(groupID, node string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.PixelClear(groupID, node)
}

// PixelHistory is a page of the timelapse.
func (a *App) PixelHistory(groupID string, from, limit int) (api.PixelHistoryDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.PixelHistoryDTO{}, errNodeNotStarted
	}
	return n.PixelHistory(groupID, from, limit)
}

// PixelExport asks where to save the wall as a picture and writes it there at the scale; it returns the path
// ("" when the dialog was cancelled).
func (a *App) PixelExport(groupID, title string, scale int) (string, error) {
	n := a.getAPI()
	if n == nil {
		return "", errNodeNotStarted
	}
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	path, err := runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{
		Title:           "Save the wall as a picture",
		DefaultFilename: safeFileName(title) + ".png",
		Filters:         []runtime.FileFilter{{DisplayName: "PNG (*.png)", Pattern: "*.png"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(path), ".png") {
		path += ".png"
	}
	return path, n.PixelExport(groupID, scale, path)
}
