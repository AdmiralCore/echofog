import { writable } from 'svelte/store';
import { App } from '../api.js';

/** Files chosen at once that wait for a caption: { conv, files: [{ token, name, size }], channel, thread }. */
export const albumDraft = writable(null);

/** The picture viewer: { conv, m, index } of an album message, or null. */
export const viewer = writable(null);

export const openViewer = (conv, m, index) => viewer.set({ conv, m, index });
export const closeViewer = () => viewer.set(null);

const KEPT = 30;
const pictures = new Map(); // fid -> Promise of a data URL, the least lately asked first

/** A picture that is on this computer, as the window can draw it; '' when it cannot. */
export function pictureOf(fid) {
  let p = pictures.get(fid);
  if (p) pictures.delete(fid);
  else p = App.TransferPicture(fid).then((url) => url || '').catch(() => { pictures.delete(fid); return ''; });
  pictures.set(fid, p);
  if (pictures.size > KEPT) pictures.delete(pictures.keys().next().value);
  return p;
}

export function clearAlbums() {
  albumDraft.set(null);
  viewer.set(null);
  pictures.clear();
}
