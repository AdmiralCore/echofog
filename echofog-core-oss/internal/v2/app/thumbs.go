package app

// Thumbnails travel in the metadata of a message (docs/protocol/v2/album.md §3).
const (
	// GroupThumbBytes is the most bytes of the thumbnail of one attachment of a group.
	GroupThumbBytes = 6 << 10
	// DirectThumbBytes is the most bytes of one thumbnail of an album of a direct chat.
	DirectThumbBytes = 3 << 10
	// DirectThumbsTotal is the most bytes of all thumbnails of one album message.
	DirectThumbsTotal = 30 << 10
)
