import { isMedia } from './album.js';

// Thumbnails that arrive in the metadata of a message (docs/protocol/v2/album.md §3). They are somebody else's bytes:
// the size is checked before they are unpacked, then the signature, then the size of the picture as its own header
// says it. What fails is dropped without a word. What passes is drawn only as the src of an img.

export const GROUP_THUMB = 6 << 10;
export const DM_THUMB = 3 << 10;
export const DM_THUMBS = 30 << 10;

const SIDE = 192;
const OLD_THUMB = 16 << 10; // what the older keys of a file were held to

/** The thumbnail t = { m, w, h, b } as { url, w, h }, or null. */
export function thumbOf(t, max) {
  const b = t?.b;
  if (typeof b !== 'string' || !b || b.length > 4 * Math.ceil(max / 3) || b.length % 4 || !/^[A-Za-z0-9+/]+={0,2}$/.test(b)) return null;
  if (t.m !== 'image/jpeg' && t.m !== 'image/webp') return null;
  const s = atob(b);
  if (s.length > max) return null;
  const size = (t.m === 'image/jpeg' ? jpegSize : webpSize)(s);
  if (!size || size.w !== t.w || size.h !== t.h || size.w < 1 || size.h < 1 || size.w > SIDE || size.h > SIDE) return null;
  return { url: `data:${t.m};base64,${b}`, w: size.w, h: size.h };
}

const parsed = (meta) => {
  if (!meta || !meta.includes('"thumb"')) return null;
  try { return JSON.parse(meta)?.thumb || null; } catch (_) { return null; }
};

/** The thumbnail of the file a message of a group carries, or null. */
export const fileThumb = (meta) => thumbOf(parsed(meta), GROUP_THUMB);

/** The thumbnails of the album message of a direct chat that names n files: a place for each, null where there is none. */
export function dmThumbs(meta, n) {
  const list = parsed(meta);
  let total = 0;
  return Array.from({ length: n }, (_, i) => {
    const x = Array.isArray(list) ? thumbOf(list[i], DM_THUMB) : null;
    if (!x) return null;
    const b = list[i].b;
    const bytes = (b.length / 4) * 3 - (b.endsWith('==') ? 2 : b.endsWith('=') ? 1 : 0);
    if (total + bytes > DM_THUMBS) return null;
    total += bytes;
    return x;
  });
}

/** What a file message shows of its picture before the file is here: { thumb, w, h }, thumb '' when nothing. */
export function messageThumb(meta, file) {
  const older = () => thumbOf({ m: 'image/jpeg', w: file.w, h: file.h, b: file.thumb }, OLD_THUMB);
  const x = isMedia(file.name) ? fileThumb(meta) || (file.thumb ? older() : null) : null;
  return x ? { thumb: x.url, w: x.w, h: x.h } : { thumb: '', w: 0, h: 0 };
}

const u16 = (s, i) => (s.charCodeAt(i) << 8) | s.charCodeAt(i + 1);
const le = (s, i, n) => { let v = 0; for (let k = n - 1; k >= 0; k--) v = v * 256 + s.charCodeAt(i + k); return v; };

// the frame of a JPEG: exactly one, before the first scan
function jpegSize(s) {
  if (u16(s, 0) !== 0xffd8) return null;
  let size = null;
  for (let i = 2; i + 4 <= s.length;) {
    if (s.charCodeAt(i) !== 0xff) return null;
    const mark = s.charCodeAt(i + 1);
    if (mark === 0xff) { i++; continue; }
    if (mark === 0x01 || (mark >= 0xd0 && mark <= 0xd7)) { i += 2; continue; }
    // below the frames no marker starts a segment: a decoder drops "FF 00" and hunts on inside what a length would skip
    if (mark < 0xc0) return null;
    const n = u16(s, i + 2);
    if (mark === 0xd8 || mark === 0xd9 || n < 2 || i + 2 + n > s.length) return null;
    if (mark >= 0xc0 && mark <= 0xcf && mark !== 0xc4 && mark !== 0xc8 && mark !== 0xcc) {
      if (size || n < 8) return null;
      size = { h: u16(s, i + 5), w: u16(s, i + 7) };
    }
    if (mark === 0xda) return size;
    i += 2 + n;
  }
  return null;
}

// a still WebP: one picture, and a canvas, when it names one, of the same size
function webpSize(s) {
  if (s.slice(0, 4) !== 'RIFF' || s.slice(8, 12) !== 'WEBP' || le(s, 4, 4) + 8 !== s.length) return null;
  let canvas = null;
  let pic = null;
  for (let i = 12; i < s.length;) {
    if (i + 8 > s.length) return null;
    const id = s.slice(i, i + 4);
    const n = le(s, i + 4, 4);
    const at = i + 8;
    if (at + n > s.length) return null;
    if (id === 'VP8X') {
      if (canvas || n < 10 || s.charCodeAt(at) & 2) return null;
      canvas = { w: le(s, at + 4, 3) + 1, h: le(s, at + 7, 3) + 1 };
    } else if (id === 'VP8 ') {
      if (pic || n < 10 || s.slice(at + 3, at + 6) !== '\x9d\x01\x2a') return null;
      pic = { w: le(s, at + 6, 2) & 0x3fff, h: le(s, at + 8, 2) & 0x3fff };
    } else if (id === 'VP8L') {
      if (pic || n < 5 || s.charCodeAt(at) !== 0x2f) return null;
      const bits = le(s, at + 1, 4);
      pic = { w: (bits & 0x3fff) + 1, h: ((bits >>> 14) & 0x3fff) + 1 };
    } else if (id === 'ANIM' || id === 'ANMF') return null;
    i = at + n + (n & 1);
  }
  if (!pic || (canvas && (canvas.w !== pic.w || canvas.h !== pic.h))) return null;
  return pic;
}
