// The pixel wall of a space (docs/protocol/v2/pixelwall.md): the helpers the view uses. Pure functions
// only, so the rules (the palette, the timelapse, the wait, the pace of the playback) can be tested
// without a browser. What counts as a pixel is decided by the node from the group's log; this file
// only draws what the node says.

import { autoPlayAllowed } from './feed.js';

/** The sixteen colours of the format (pixelwall.md §2), by palette index. */
export const PALETTE = [
  '#FFFFFF', '#E4E4E4', '#888888', '#222222', '#FFA7D1', '#E50000', '#E59500', '#A06A42',
  '#E5D900', '#94E044', '#02BE01', '#00D3DD', '#0083C7', '#0000EA', '#CF6EE4', '#820080',
];

/** The value of a cell nobody painted. */
export const EMPTY = 255;

/** The limits the node holds the settings to (pixelwall.md §1). */
export const LIMITS = { minSide: 8, maxSide: 256, minInterval: 10, maxInterval: 86400, defaultSide: 128, defaultInterval: 300 };

/** The timelapse never redraws more than three times a second (nothing flashes faster). */
export const PLAY_MAX_REDRAWS_PER_SEC = 3;
export const PLAY_TICK_MS = Math.ceil(1000 / PLAY_MAX_REDRAWS_PER_SEC) + 1; // 335 ms

/** How long a whole timelapse takes to play, at most (seconds). */
export const PLAY_TARGET_SECONDS = 20;

/** Cells of a wall as the node sends them (base64 or a list of numbers) as a Uint8Array. */
export function cellsOf(wall) {
  const c = wall && wall.cells;
  if (!c) return new Uint8Array(0);
  if (typeof c === 'string') {
    try {
      const bin = atob(c);
      const out = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
      return out;
    } catch (_) {
      return new Uint8Array(0);
    }
  }
  return Uint8Array.from(c);
}

/** How opaque a pixel that nobody has confirmed yet is drawn (pixelwall.md §9.1). */
export const PENDING_ALPHA = 0.5;

/** Per cell, 1 when its last writer is not confirmed yet (base64 or a list), as a Uint8Array. */
export function pendingOf(wall) {
  return cellsOf({ cells: wall && wall.pending });
}

/** The state of the limit for the screen: how many unconfirmed pixels the account has, of how many. */
export function limitOf(wall) {
  const max = (wall && wall.maxUnconfirmed) || 0;
  const n = (wall && wall.unconfirmed) || 0;
  return { n, max, full: max > 0 && n >= max };
}

/** The wall after the first `k` frames of the timelapse (frames are {x, y, c}); nothing outside w x h is drawn. */
export function gridAt(w, h, frames, k) {
  const cells = new Uint8Array(Math.max(0, w * h)).fill(EMPTY);
  const n = Math.max(0, Math.min(k, frames.length));
  for (let i = 0; i < n; i++) {
    const f = frames[i];
    if (f.x >= 0 && f.y >= 0 && f.x < w && f.y < h && f.c >= 0 && f.c < PALETTE.length) cells[f.y * w + f.x] = f.c;
  }
  return cells;
}

/** How many frames one tick of the playback adds so the whole timelapse takes about PLAY_TARGET_SECONDS. */
export function framesPerTick(total) {
  const ticks = Math.max(1, Math.floor((PLAY_TARGET_SECONDS * 1000) / PLAY_TICK_MS));
  return Math.max(1, Math.ceil(total / ticks));
}

/** The next frame count of the playback after one tick; it stops at the end. */
export function nextFrame(k, total) {
  return Math.min(total, k + framesPerTick(total));
}

/** Seconds left until the next pixel may be placed (0 when now). `nextAt` and `now` are ms. */
export function waitLeft(nextAt, now) {
  if (!nextAt || nextAt <= now) return 0;
  return Math.ceil((nextAt - now) / 1000);
}

/** "m:ss" for a wait in seconds. */
export function clock(secs) {
  const s = Math.max(0, Math.floor(secs));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

/** The cell under a point of the canvas: `rect` is its box, `w` x `h` the wall. null outside. */
export function cellFromPoint(px, py, rect, w, h) {
  if (!rect || !rect.width || !rect.height) return null;
  const x = Math.floor(((px - rect.left) / rect.width) * w);
  const y = Math.floor(((py - rect.top) / rect.height) * h);
  if (x < 0 || y < 0 || x >= w || y >= h) return null;
  return { x, y };
}

/** The size of a cell in screen pixels so the wall fits `box` and stays a whole number of pixels per cell. */
export function cellSize(w, h, box) {
  return Math.max(1, Math.floor(box / Math.max(w, h, 1)));
}

/** Autoplay is off when the system or the user asks for less motion; a press still plays. */
export const timelapseAutoplay = autoPlayAllowed;

/** Settings the person typed, as the node wants them: sides in cells, the interval in seconds (null: not valid). */
export function settingsOf({ side, minutes, enabled }) {
  const s = Math.round(Number(side));
  const secs = Math.round(Number(minutes) * 60);
  if (!Number.isFinite(s) || !Number.isFinite(secs)) return null;
  if (s < LIMITS.minSide || s > LIMITS.maxSide || secs < LIMITS.minInterval || secs > LIMITS.maxInterval) return null;
  return { enabled: !!enabled, width: s, height: s, intervalSecs: secs };
}
