// The client side of docs/protocol/v2/doodles.md: the delta encoding of points, the metadata
// block a doodle travels in, and its limits. Pure functions, so the node tests and the canvas
// component share exactly the same reading of the format.

export const GRID_W = 1024;
export const GRID_H = 768;
export const MAX_META = 4096;
export const MAX_LAYERS = 8;
export const MAX_STROKES = 64;
export const MAX_STROKE_POINTS = 512;
export const MAX_POINTS = 2048;
export const MAX_WIDTH = 64;
export const MAX_TIME = 300000;
export const VERSION = 1;

export const PALETTE = [
  '#1b1b1f', '#ffffff', '#e5484d', '#f5a524', '#f2d14e', '#ec4899',
  '#2f6fed', '#8b5cf6', '#0ea5a4', '#65a30d', '#a16207', '#6b7280',
];

const HEX32 = /^[0-9a-f]{32}$/;
const HEX = /^(?:[0-9a-f]{2})+$/;

function zigzag(n) {
  return n < 0 ? -n * 2 - 1 : n * 2;
}

function unzigzag(u) {
  return u % 2 ? -(u + 1) / 2 : u / 2;
}

function toBase64Url(bytes) {
  let s = '';
  for (const b of bytes) s += String.fromCharCode(b);
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function fromBase64Url(str) {
  if (!/^[A-Za-z0-9_-]*$/.test(str) || str.length % 4 === 1) throw new Error('doodle: bad base64url');
  const pad = '==='.slice(0, (4 - (str.length % 4)) % 4);
  const bin = atob(str.replace(/-/g, '+').replace(/_/g, '/') + pad);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

/** Encodes points as base64url of zig-zag LEB128 deltas (spec §4). */
export function encodePoints(points) {
  const bytes = [];
  const put = (u) => {
    let n = u;
    while (n >= 128) {
      bytes.push((n % 128) | 128);
      n = Math.floor(n / 128);
    }
    bytes.push(n);
  };
  let prev = null;
  for (const p of points) {
    const vals = prev
      ? [p.t - prev.t, p.x - prev.x, p.y - prev.y, p.p - prev.p]
      : [p.t, p.x, p.y, p.p];
    for (const v of vals) put(zigzag(Math.round(v)));
    prev = p;
  }
  return toBase64Url(bytes);
}

/** Reads the string back; throws on a malformed one. */
export function decodePoints(p) {
  if (!p) return [];
  const bytes = fromBase64Url(p);
  if (toBase64Url(bytes) !== p) throw new Error('doodle: not canonical');
  const out = [];
  let at = 0;
  const read = () => {
    let v = 0;
    for (let i = 0; i < 10 && at < bytes.length; i++) {
      const b = bytes[at++];
      v += (b & 127) * 2 ** (7 * i);
      if (!(b & 128)) {
        if (i > 0 && b === 0) throw new Error('doodle: long varint');
        return v;
      }
    }
    throw new Error('doodle: bad varint');
  };
  let prev = null;
  while (at < bytes.length) {
    const vals = [unzigzag(read()), unzigzag(read()), unzigzag(read()), unzigzag(read())];
    if (prev && vals[0] < 0) throw new Error('doodle: time goes back');
    const pt = prev
      ? { t: prev.t + vals[0], x: prev.x + vals[1], y: prev.y + vals[2], p: prev.p + vals[3] }
      : { t: vals[0], x: vals[1], y: vals[2], p: vals[3] };
    if (pt.t < 0 || pt.t > MAX_TIME || pt.x < 0 || pt.x >= GRID_W || pt.y < 0 || pt.y >= GRID_H || pt.p < 0 || pt.p > 255) {
      throw new Error('doodle: point outside the grid');
    }
    out.push(pt);
    if (out.length > MAX_STROKE_POINTS) throw new Error('doodle: too many points');
    prev = pt;
  }
  return out;
}

function validStroke(s, total) {
  if (!s || typeof s !== 'object') return null;
  const w = Math.round(s.w);
  const c = Math.round(s.c);
  const tool = s.tool === 'eraser' ? 'eraser' : 'pen';
  const t = Math.round(s.t);
  if (!(w >= 1 && w <= MAX_WIDTH) || !(c >= 0 && c <= PALETTE.length - 1)) return null;
  if (!Number.isFinite(t) || t < 0 || t > MAX_TIME || typeof s.p !== 'string') return null;
  let points;
  try { points = decodePoints(s.p); } catch (_) { return null; }
  if (!points.length || points.length > MAX_STROKE_POINTS) return null;
  if (points[0].t !== t) return null;
  total.n += points.length;
  if (total.n > MAX_POINTS) return null;
  return { t, w, c, tool, p: s.p, points };
}

function normalizeLayer(d, metaLen) {
  if (!d || typeof d !== 'object' || Array.isArray(d)) return null;
  if (metaLen > MAX_META) return null;
  if (d.v !== VERSION || !Number.isInteger(d.layer) || d.layer < 0 || d.layer >= MAX_LAYERS) return null;
  if (d.layer === 0) {
    if (d.base) return null;
  } else if (!HEX32.test(d.base || '')) {
    return null;
  }
  if (d.ref != null) {
    const r = d.ref;
    if (Array.isArray(d.strokes) && d.strokes.length) return null;
    if (!r || typeof r.id !== 'string' || !r.id || typeof r.name !== 'string' || !r.name || r.name.length > 64) return null;
    if (!Number.isFinite(r.size) || r.size <= 0 || !HEX.test(r.root || '')) return null;
    return { v: VERSION, base: d.base || '', layer: d.layer, ref: { id: r.id, name: r.name, size: r.size, root: r.root }, strokes: [] };
  }
  if (!Array.isArray(d.strokes) || !d.strokes.length || d.strokes.length > MAX_STROKES) return null;
  const total = { n: 0 };
  const strokes = [];
  for (const s of d.strokes) {
    const parsed = validStroke(s, total);
    if (!parsed) return null;
    strokes.push(parsed);
  }
  return { v: VERSION, base: d.base || '', layer: d.layer, strokes };
}

/** Reads a metadata string; null when there is no drawing or it cannot be used (spec §9). */
export function parseDoodle(meta) {
  if (typeof meta !== 'string' || !meta.trim()) return null;
  let top;
  try { top = JSON.parse(meta); } catch (_) { return null; }
  if (!top || typeof top !== 'object' || Array.isArray(top) || top.doodle == null) return null;
  return normalizeLayer(top.doodle, meta.length);
}

/** Builds the metadata string of one layer, or throws when it breaks a limit. */
export function encodeDoodle({ base = '', layer = 0, strokes = [] } = {}) {
  const wire = strokes.map((s) => {
    const points = (s.points || []).map((p) => ({
      t: Math.max(0, Math.min(MAX_TIME, Math.round(p.t))),
      x: Math.max(0, Math.min(GRID_W - 1, Math.round(p.x))),
      y: Math.max(0, Math.min(GRID_H - 1, Math.round(p.y))),
      p: Math.max(0, Math.min(255, Math.round(p.p ?? 128))),
    }));
    return {
      t: points.length ? points[0].t : 0,
      w: s.w,
      c: s.c,
      tool: s.tool === 'eraser' ? 'eraser' : 'pen',
      p: encodePoints(points),
    };
  });
  const doodle = { v: VERSION, layer, strokes: wire };
  if (base) doodle.base = base;
  const meta = JSON.stringify({ doodle });
  if (!normalizeLayer(doodle, meta.length)) throw new Error('doodle: over a limit');
  return meta;
}

// The recording helpers Doodle.svelte uses. A stroke's `t` is the moment it began, counted from
// the start of the drawing (spec §3); its points carry the same base, so the first point's time
// equals the stroke's time (spec §4) and the picture can be played back in the order it was drawn.

function clampTime(t) {
  return Math.max(0, Math.min(MAX_TIME, Math.round(t)));
}

function clampPoint(x, y, pressure) {
  return {
    x: Math.max(0, Math.min(GRID_W - 1, Math.round(x))),
    y: Math.max(0, Math.min(GRID_H - 1, Math.round(y))),
    p: Math.max(0, Math.min(255, Math.round(pressure ?? 128))),
  };
}

/** Starts a drawing at wall-clock `at`; every stroke time is measured from it. */
export function newDraft(at = 0, strokes = []) {
  return { startedAt: at, strokes: [...strokes], live: null };
}

/** Starts a stroke at wall-clock `at` with its first point. */
export function beginStroke(draft, { at, x, y, tool = 'pen', color = 2, width = 6, pressure = 128 }) {
  const t = clampTime(at - draft.startedAt);
  const pt = clampPoint(x, y, pressure);
  draft.live = {
    t,
    w: Math.max(1, Math.min(MAX_WIDTH, Math.round(width))),
    c: Math.max(0, Math.min(PALETTE.length - 1, Math.round(color))),
    tool: tool === 'eraser' ? 'eraser' : 'pen',
    points: [{ t, ...pt }],
    startedAt: at,
  };
  return draft.live;
}

/**
 * Adds a point at wall-clock `at` when the pointer has moved or time has passed. Returns the live
 * stroke, or null when the sample was too close to the previous one (the sender coalesces points).
 */
export function extendStroke(draft, { at, x, y, pressure = 128, minDt = 16, minDist = 4 }) {
  const s = draft && draft.live;
  if (!s || s.points.length >= MAX_STROKE_POINTS) return null;
  const pt = clampPoint(x, y, pressure);
  const last = s.points[s.points.length - 1];
  const t = clampTime(s.t + Math.max(0, at - s.startedAt));
  if (t - last.t < minDt && Math.abs(pt.x - last.x) + Math.abs(pt.y - last.y) < minDist) return null;
  s.points.push({ t, ...pt });
  return s;
}

/** Ends the current stroke; it becomes part of the draft. */
export function endStroke(draft) {
  const s = draft && draft.live;
  draft.live = null;
  if (!s || !s.points.length) return null;
  const stroke = { t: s.t, w: s.w, c: s.c, tool: s.tool, points: s.points };
  draft.strokes.push(stroke);
  return stroke;
}

/** The frames an editor paints: the lower layers of the chain, then the layer being drawn. */
export function doodleEditFrames(below, layer, strokes) {
  const out = [];
  for (const l of below || []) {
    const d = l && l.doodle;
    if (!d || typeof d.layer !== 'number' || d.layer >= layer) continue;
    out.push({
      id: l.id,
      layer: d.layer,
      strokes: (d.strokes || []).map((s) => ({ stroke: s, visible: (s.points || []).length })),
    });
  }
  out.sort((a, b) => a.layer - b.layer || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  out.push({
    id: '',
    layer,
    strokes: (strokes || []).map((s) => ({ stroke: s, visible: (s.points || []).length })),
  });
  return out;
}

/** A layer whose strokes are in a file this version cannot fetch: a note, never a blank canvas. */
export function doodleIsRef(d) {
  return !!(d && d.ref && (!d.strokes || d.strokes.length === 0));
}


