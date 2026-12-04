package app

import (
	"encoding/json"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/services/filexfer"
)

// Thumbnails travel in the metadata of a message (docs/protocol/v2/album.md §3).
const (
	// GroupThumbBytes is the most bytes of the thumbnail of one attachment of a group.
	GroupThumbBytes = 6 << 10
	// DirectThumbBytes is the most bytes of one thumbnail of an album of a direct chat.
	DirectThumbBytes = 3 << 10
	// DirectThumbsTotal is the most bytes of all thumbnails of one album message.
	DirectThumbsTotal = 30 << 10
	// directThumbRoom is what the thumbnails of an album of a direct chat share: in base64, with the ids of the files,
	// they must fit the metadata of one message (convlog.MaxTextLen), which is less than DirectThumbsTotal.
	directThumbRoom = 11 << 10
)

// thumbTag is a thumbnail in the metadata of a message.
type thumbTag struct {
	M string `json:"m"`
	W int    `json:"w"`
	H int    `json:"h"`
	B string `json:"b"`
}

// thumbOfFile is the thumbnail of the picture at path, at most max bytes, or nil when it gets none.
func thumbOfFile(path string, max int) *thumbTag {
	b, w, h, ok := filexfer.ThumbnailWithin(path, max)
	if !ok {
		return nil
	}
	return &thumbTag{M: "image/jpeg", W: w, H: h, B: b}
}

// directThumbs is the thumbnails of an album of a direct chat, one place for each file; nil when no file has one.
func directThumbs(paths []string) []*thumbTag {
	out, any := make([]*thumbTag, len(paths)), false
	for i, p := range paths {
		out[i] = thumbOfFile(p, min(DirectThumbBytes, directThumbRoom/len(paths)))
		any = any || out[i] != nil
	}
	if !any {
		return nil
	}
	return out
}

// withThumb adds the key "thumb" to the metadata of a message. Metadata that would grow past what a message holds
// stays as it was: a message goes without its thumbnail rather than not at all.
func withThumb(metadata string, thumb any) string {
	m := map[string]any{}
	if metadata != "" {
		var have map[string]json.RawMessage
		if json.Unmarshal([]byte(metadata), &have) != nil {
			return metadata
		}
		for k, v := range have {
			m[k] = v
		}
	}
	m["thumb"] = thumb
	b, err := json.Marshal(m)
	if err != nil || len(b) > convlog.MaxTextLen {
		return metadata
	}
	return string(b)
}
