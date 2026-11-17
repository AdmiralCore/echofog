// Live avatars (MSG-AVA-1, docs/protocol/v2/avatars-live.md): the screen part. A member set is up to six small
// pictures; the viewer picks one locally from the voice level the call already measures. Nothing in this file
// reads the microphone or sends anything: it only decides what to show.

export const MAX_POSES = 6;
export const MAX_POSE_BYTES = 43008;
export const MAX_SET_BYTES = 262144;
export const MAX_SIDE = 512;
/** The shortest time a pose stays (ms): 3 changes a second at most (the ring of a speaker holds 340). */
export const POSE_HOLD = 350;
/** The longest fade from one pose to the next (ms); reduced motion cuts. */
export const FADE_MS = 120;

const PNG = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
const asc = (b, at, s) => [...s].every((c, i) => b[at + i] === c.charCodeAt(0));
const u32 = (b, at) => ((b[at] << 24) | (b[at + 1] << 16) | (b[at + 2] << 8) | b[at + 3]) >>> 0;

/** An APNG has an acTL chunk before the first IDAT. Walks the chunks of the file only (at most as many as fit). */
function pngAnimated(b) {
  let at = 8;
  while (at + 12 <= b.length) {
    const len = u32(b, at);
    if (asc(b, at + 4, 'acTL')) return true;
    if (asc(b, at + 4, 'IDAT')) return false;
    at += 12 + len;
  }
  return false;
}

/** The format and the size a PNG or WebP header claims: { mime, w, h } or null. No pixel is decoded. */
export function imageHeader(b) {
  if (!b || b.length < 24) return null;
  if (PNG.every((v, i) => b[i] === v)) {
    if (u32(b, 8) !== 13 || !asc(b, 12, 'IHDR')) return null;
    return { mime: 'image/png', w: u32(b, 16), h: u32(b, 20), animated: pngAnimated(b) };
  }
  if (b.length >= 30 && asc(b, 0, 'RIFF') && asc(b, 8, 'WEBP')) {
    if (asc(b, 12, 'VP8X')) return { mime: 'image/webp', w: 1 + (b[24] | (b[25] << 8) | (b[26] << 16)), h: 1 + (b[27] | (b[28] << 8) | (b[29] << 16)), animated: (b[20] & 0x02) !== 0 };
    if (asc(b, 12, 'VP8L') && b[20] === 0x2f) {
      const v = (b[21] | (b[22] << 8) | (b[23] << 16) | (b[24] << 24)) >>> 0;
      return { mime: 'image/webp', w: (v & 0x3fff) + 1, h: ((v >>> 14) & 0x3fff) + 1 };
    }
    if (asc(b, 12, 'VP8 ') && b[23] === 0x9d && b[24] === 0x01 && b[25] === 0x2a) {
      return { mime: 'image/webp', w: (b[26] | (b[27] << 8)) & 0x3fff, h: (b[28] | (b[29] << 8)) & 0x3fff };
    }
  }
  return null;
}

/** A local file before it is sent: '' when it is fine, else 'format', 'big' or 'size' (the node checks it again). */
export function checkFile(bytes) {
  const h = imageHeader(bytes);
  if (!h || h.animated) return 'format';
  if (bytes.length > MAX_POSE_BYTES) return 'big';
  if (h.w < 1 || h.h < 1 || h.w > MAX_SIDE || h.h > MAX_SIDE) return 'size';
  return '';
}

const B64_MAX = Math.ceil(MAX_POSE_BYTES / 3) * 4 + 4;

function fromBase64(s) {
  if (typeof s !== 'string' || s.length > B64_MAX) return null;
  try {
    const bin = atob(s);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  } catch (_) {
    return null;
  }
}

/**
 * A member set as the node told it ({ node, poses: [6 base64] }), judged again here: a set that breaks a limit is
 * dropped whole. Result { node, poses: [dataUrl|'' x6], present: [slots] } or null (the ordinary avatar is shown).
 */
export function readSet(dto) {
  if (!dto || typeof dto !== 'object' || !Array.isArray(dto.poses) || dto.poses.length > MAX_POSES) return null;
  const poses = Array(MAX_POSES).fill('');
  const present = [];
  let total = 0;
  for (let i = 0; i < dto.poses.length; i++) {
    const s = dto.poses[i];
    if (s === '' || s == null) continue;
    const bytes = fromBase64(s);
    if (!bytes || bytes.length === 0 || checkFile(bytes) !== '') return null;
    total += bytes.length;
    if (total > MAX_SET_BYTES) return null;
    poses[i] = `data:${imageHeader(bytes).mime};base64,${s}`;
    present.push(i);
  }
  if (present[0] !== 0) return null; // no first pose: the ordinary avatar
  return { node: String(dto.node || ''), poses, present };
}

/** A set that moves: the first pose and at least one more. One pose alone is a still picture. */
export const isLive = (set) => !!set && set.present.length >= 2 && set.present[0] === 0;

/** The set to show: null (the ordinary avatar) when the viewer turned live avatars off. */
export const shownSet = (set, on) => (on ? set : null);

/**
 * The slot to show for a member: slot 0 when silent; else a band of the other present slots from the level of the
 * voice (0..1, as the speaking ring draws it). -1 for no set.
 */
export function pickSlot(set, speaking, level) {
  if (!set) return -1;
  const others = set.present.filter((s) => s > 0);
  if (!speaking || others.length === 0) return 0;
  const l = Math.max(0, Math.min(1, Number(level) || 0));
  return others[Math.min(others.length - 1, Math.floor(l * others.length))];
}

/** Holds each pose POSE_HOLD ms: step(wanted slot, now ms) gives the slot to show. The first one is at once. */
export function poseGate() {
  let cur = null;
  let at = -Infinity;
  return {
    step(want, now) {
      if (cur === null) { cur = want; return cur; }
      if (want === cur || now - at < POSE_HOLD) return cur;
      cur = want;
      at = now;
      return cur;
    },
    get at() { return at; },
  };
}

/** The fade between two poses (ms): a cut when motion is reduced. */
export const fadeMs = (reduced) => (reduced ? 0 : FADE_MS);
/** No bounce or zoom in any mode. */
export const bounce = () => false;
