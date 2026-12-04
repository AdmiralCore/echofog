// Thumbnails that arrive in the metadata of a message (docs/protocol/v2/album.md §3).

export const GROUP_THUMB = 6 << 10;
export const DM_THUMB = 3 << 10;
export const DM_THUMBS = 30 << 10;

export const thumbOf = () => null;
export const fileThumb = () => null;
export const dmThumbs = () => [];
