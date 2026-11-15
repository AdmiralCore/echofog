package node

// The pixel wall of a group (MSG-FUN-2). It has no v1 counterpart, so it is not part of the domain backends:
// it exists only while the app layer is attached, and says ErrV2NotBuilt otherwise. A pixel is a record of the
// group's log that is not a message; the screen hears of a change as a group:event of kind "pixel".

// PixelWallDTO is a group's wall. Cells is Width*Height palette indexes (0..15, 255 for an empty cell) as base64.
type PixelWallDTO struct {
	Configured   bool   `json:"configured"`
	Enabled      bool   `json:"enabled"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	IntervalSecs int    `json:"intervalSecs"`
	Cells        []byte `json:"cells"`
	Counted      int    `json:"counted"`
	NextAt       int64  `json:"nextAt"` // ms; 0: the next pixel may be placed now
	CanPlace     bool   `json:"canPlace"`
	CanSetup     bool   `json:"canSetup"`
	Closed       bool   `json:"closed"`
}

// PixelFrameDTO is one counted pixel of the timelapse.
type PixelFrameDTO struct {
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Color  int    `json:"c"`
	Author string `json:"a,omitempty"` // node ID
	TS     int64  `json:"t"`           // ms
}

// PixelHistoryDTO is a page of the timelapse and how many pixels there are in all.
type PixelHistoryDTO struct {
	Frames []PixelFrameDTO `json:"frames"`
	Total  int             `json:"total"`
}

// PixelWall is the wall of a group.
func (n *NodeApi) PixelWall(groupID string) (PixelWallDTO, error) {
	b, err := n.v2msg()
	if err != nil {
		return PixelWallDTO{}, err
	}
	w, err := b.app.PixelWall(groupID)
	if err != nil {
		return PixelWallDTO{}, v2Err(err)
	}
	return PixelWallDTO{Configured: w.Configured, Enabled: w.Enabled, Width: w.Width, Height: w.Height, IntervalSecs: w.IntervalSecs,
		Cells: w.Cells, Counted: w.Counted, NextAt: w.NextAt, CanPlace: w.CanPlace, CanSetup: w.CanSetup, Closed: w.Closed}, nil
}

// PixelPlace places a pixel (x, y from the top left, color 0..15).
func (n *NodeApi) PixelPlace(groupID string, x, y, color int) error {
	b, err := n.v2msg()
	if err != nil {
		return err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(b.app.PixelPlace(ctx, groupID, x, y, color))
}

// PixelSetup sets the wall up (who manages the group's channels).
func (n *NodeApi) PixelSetup(groupID string, enabled bool, width, height, intervalSecs int) error {
	b, err := n.v2msg()
	if err != nil {
		return err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(b.app.PixelSetup(ctx, groupID, enabled, width, height, intervalSecs))
}

// PixelHistory is a page of the timelapse.
func (n *NodeApi) PixelHistory(groupID string, from, limit int) (PixelHistoryDTO, error) {
	b, err := n.v2msg()
	if err != nil {
		return PixelHistoryDTO{}, err
	}
	frames, total, err := b.app.PixelHistory(groupID, from, limit)
	if err != nil {
		return PixelHistoryDTO{}, v2Err(err)
	}
	out := PixelHistoryDTO{Frames: make([]PixelFrameDTO, 0, len(frames)), Total: total}
	for _, f := range frames {
		out.Frames = append(out.Frames, PixelFrameDTO{X: f.X, Y: f.Y, Color: f.Color, Author: f.Author, TS: f.TS})
	}
	return out, nil
}

// PixelExport writes the wall as a PNG at a whole scale 1..16.
func (n *NodeApi) PixelExport(groupID string, scale int, path string) error {
	b, err := n.v2msg()
	if err != nil {
		return err
	}
	return v2Err(b.app.PixelExport(groupID, scale, path))
}
