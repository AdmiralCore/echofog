// Albums (docs/protocol/v2/album.md): the pure rules of the window.

export const MAX_ALBUM = 10;

export const isMedia = (_name) => false;
export const groupTag = (_meta) => null;
export const dmTag = (_meta) => null;
export const collapse = (list) => ({ list, shownAs: {} });
export const layout = (_n) => ({ kind: '', shown: 0, more: 0 });
export const step = (index, _delta, _n) => index;
export const makesAlbum = (_files) => false;
