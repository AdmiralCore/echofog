// Files of the window backgrounds, kept in the window's own IndexedDB (nothing leaves the device, no Go code).
// A picture is made smaller before it is kept; the file of a window is replaced or deleted with the choice.
import { mediaOverlay } from './look/overlay.js';
export const MAX_SIDE = 2560;
const DB = 'echofog-look';
const STORE = 'bg';

/** The size that fits max on the long side, never larger than the picture itself. */
export function fitSize(w, h, max = MAX_SIDE) {
  const k = Math.min(1, max / Math.max(w, h));
  return { w: Math.max(1, Math.round(w * k)), h: Math.max(1, Math.round(h * k)) };
}

export const bgKey = (zone) => 'bg-' + zone;

function open(idb = globalThis.indexedDB) {
  return new Promise((resolve, reject) => {
    const r = idb.open(DB, 1);
    r.onupgradeneeded = () => r.result.createObjectStore(STORE);
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
}

async function run(mode, fn) {
  const db = await open();
  try {
    return await new Promise((resolve, reject) => {
      const tx = db.transaction(STORE, mode);
      const req = fn(tx.objectStore(STORE));
      tx.oncomplete = () => resolve(req && req.result);
      tx.onerror = tx.onabort = () => reject(tx.error);
    });
  } finally {
    db.close();
  }
}

/** Keeps a file for a window (a Blob), replacing the old one. */
export const putBg = (zone, blob) => run('readwrite', (s) => s.put(blob, bgKey(zone)));
/** The kept file of a window, or undefined (also when the browser has cleared it). */
export const getBg = (zone) => {
  const g = mediaOverlay(zone); // the open group's own picture or video, held in memory (look/overlay.js)
  return g !== undefined ? Promise.resolve(g) : run('readonly', (s) => s.get(bgKey(zone))).catch(() => undefined);
};
export const delBg = (zone) => run('readwrite', (s) => s.delete(bgKey(zone)));

/** Asks the browser not to clear what is kept when the disk is short; no answer is needed. */
export function keepStorage() {
  try { return navigator.storage && navigator.storage.persist ? navigator.storage.persist() : Promise.resolve(false); } catch (_) { return Promise.resolve(false); }
}

/** The kind a picture is kept as: PNG and GIF may have transparent parts, so they stay PNG (a JPEG would turn them black); WebP stays WebP; the rest is JPEG. */
export function keptType(type) {
  if (type === 'image/png' || type === 'image/gif') return 'image/png';
  if (type === 'image/webp') return 'image/webp';
  return 'image/jpeg';
}

/** A picture file as a Blob of at most max px on the long side (JPEG at 0.88; PNG and WebP keep their transparency, see keptType). */
export async function shrinkImage(file, max = MAX_SIDE) {
  const img = await createImageBitmap(file);
  const { w, h } = fitSize(img.width, img.height, max);
  const c = document.createElement('canvas');
  c.width = w;
  c.height = h;
  c.getContext('2d').drawImage(img, 0, 0, w, h);
  if (img.close) img.close();
  return new Promise((resolve, reject) => c.toBlob((b) => (b ? resolve(b) : reject(new Error('the picture could not be saved'))), keptType(file && file.type), 0.88));
}

// ---- video background -------------------------------------------------------------------------------------------
export const MAX_VIDEO = 200 * 1024 * 1024;
const VIDEO_TYPES = ['video/mp4', 'video/webm'];

/** 'ok', 'size' (over the limit) or 'format' (not mp4 or webm, or empty). Whether the window can play it is checked by canPlayFile. */
export function videoVerdict(file, max = MAX_VIDEO) {
  if (!file || !VIDEO_TYPES.includes(file.type) || !(file.size > 0)) return 'format';
  return file.size > max ? 'size' : 'ok';
}

/** True when the window can play the file (H.264 and VP9 can, HEVC cannot): a muted video that reaches "canplay". */
export function canPlayFile(file, timeoutMs = 8000) {
  return new Promise((resolve) => {
    const url = URL.createObjectURL(file);
    const v = document.createElement('video');
    v.muted = true;
    v.preload = 'auto';
    let done = false;
    const end = (ok) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      v.removeAttribute('src');
      v.load();
      URL.revokeObjectURL(url);
      resolve(ok);
    };
    const timer = setTimeout(() => end(false), timeoutMs);
    v.addEventListener('canplay', () => end(v.videoWidth > 0), { once: true });
    v.addEventListener('error', () => end(false), { once: true });
    v.src = url;
  });
}

/** The video moves only when it is seen and nothing else needs the machine: window shown, motion "full", no call, layer on screen. */
export function shouldPlay({ hidden, level, inCall, visible }) {
  return !hidden && level === 'full' && !inCall && visible !== false;
}
