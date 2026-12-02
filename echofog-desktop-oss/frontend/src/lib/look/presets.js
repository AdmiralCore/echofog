// Presets of the look (PRESET-1): a snapshot of everything the panel "Appearance" sets, one JSON {"v":1,"name":…,"look":{…}}.
// Pure: no store, no DOM. The stores that read and write it are in stores/presets.js.
//
// What a preset holds: the theme (skin and scheme), the accent, the look of messages, the windows (backgrounds per zone, panel density,
// floating windows) and the switch "Theme effects". Not language, sound, privacy or anything outside the panel.
//
// Everything that comes from outside (a code, a file) goes through validatePreset: a white list of fields, colours only #rrggbb, numbers
// within the sliders, themes and scenes from the known lists, a name of plain text up to 40 characters. No CSS, no URL, no HTML in it.
// A picture or a video is never a link: it is a file attached to the .efpreset file, checked by its first bytes and by size.
import { validLook } from '../stores/look.js';
import { validZones, ZONE_IDS } from '../stores/zones.js';
import { validSkin } from '../skins.js';
import { validAccent } from '../accent.js';

export const PRESET_VERSION = 1;
export const NAME_MAX = 40;
export const OWN_MAX = 20;
export const FILE_MAX = 25 * 1024 * 1024; // the attached media of a file, together
export const CODE_PREFIX = 'efp1:';
const CODE_MAX = 20000; // characters of a pasted code
const CODE_JSON_MAX = 64 * 1024; // what a code may unpack to
const THEMES = ['system', 'light', 'dark'];
const isObj = (v) => v && typeof v === 'object' && !Array.isArray(v);

/** A name as plain text: no markup or braces, no control characters, one space between words, at most 40 characters. */
export function cleanName(v) {
  if (typeof v !== 'string') return 'Preset';
  const s = v.replace(/[\u0000-\u001f\u007f]+/g, ' ').replace(/[<>{}]/g, '').replace(/\s+/g, ' ').trim().slice(0, NAME_MAX).trim();
  return s || 'Preset';
}

const isMedia = (z) => isObj(z) && (z.type === 'image' || z.type === 'video');

/**
 * A preset read from anywhere: null when it is not one (not an object, no "v": 1, no "look"), else a clean copy where each field that is
 * wrong is the default of that field and every unknown field is gone. A picture or a video zone is kept only with {media: true}
 * (the caller has the file); otherwise the zone goes back to the theme.
 */
export function validatePreset(o, { media = false } = {}) {
  if (!isObj(o) || o.v !== PRESET_VERSION || !Object.prototype.hasOwnProperty.call(o, 'look')) return null;
  const l = isObj(o.look) ? o.look : {};
  let zs = l.zones;
  if (!media && isObj(zs) && isObj(zs.zones)) {
    const inner = {};
    for (const id of ZONE_IDS) if (Object.prototype.hasOwnProperty.call(zs.zones, id)) inner[id] = isMedia(zs.zones[id]) ? null : zs.zones[id];
    zs = { ...zs, zones: inner };
  }
  return {
    v: PRESET_VERSION,
    name: cleanName(o.name),
    look: {
      skin: validSkin(l.skin),
      theme: THEMES.includes(l.theme) ? l.theme : 'system',
      accent: validAccent(l.accent),
      fx: typeof l.fx === 'boolean' ? l.fx : true,
      msg: validLook(l.msg),
      zones: validZones(zs),
    },
  };
}

/** A preset from the state of the stores: { skin, theme, accent, fx, msg, zones }. */
export function makePreset(name, s) {
  return validatePreset({ v: PRESET_VERSION, name, look: { skin: s.skin, theme: s.theme, accent: s.accent, fx: s.fx, msg: s.msg, zones: s.zones } }, { media: true });
}

/** The state of the stores a preset stands for (what applying it writes). */
export function stateOf(p) {
  const l = p.look;
  return { skin: l.skin, theme: l.theme, accent: l.accent, fx: l.fx, msg: l.msg, zones: l.zones };
}

/** The zones of a preset that carry a picture or a video, in the order of the panel. */
export function mediaZones(p) {
  return ZONE_IDS.filter((id) => isMedia(p.look.zones.zones[id]));
}

/** The preset with the given zones back on the theme (a file of theirs is lost). */
export function dropZones(p, ids) {
  if (!ids.length) return p;
  const zs = {};
  for (const id of ZONE_IDS) zs[id] = ids.includes(id) ? null : p.look.zones.zones[id];
  return validatePreset({ ...p, look: { ...p.look, zones: { ...p.look.zones, zones: zs } } }, { media: true });
}

/** The preset without media: those zones go back to the theme. */
export function stripMedia(p) {
  return validatePreset(p, { media: false });
}

// ---- the code: "efp1:" + base64url of the deflated JSON, no media

async function pipe(bytes, stream, cap) {
  const w = stream.writable.getWriter();
  w.write(bytes).catch(() => {});
  w.close().catch(() => {});
  const r = stream.readable.getReader();
  const parts = [];
  let n = 0;
  for (;;) {
    const { done, value } = await r.read();
    if (done) break;
    n += value.length;
    if (n > cap) { try { await r.cancel(); } catch (_) { /* gone */ } throw new Error('code unpacks to too much (limit ' + cap + ' bytes)'); }
    parts.push(value);
  }
  const out = new Uint8Array(n);
  let at = 0;
  for (const p of parts) { out.set(p, at); at += p.length; }
  return out;
}

const toB64u = (bytes) => { let s = ''; for (const b of bytes) s += String.fromCharCode(b); return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, ''); };
function fromB64u(s) {
  const t = s.replace(/-/g, '+').replace(/_/g, '/');
  const bin = atob(t + '='.repeat((4 - (t.length % 4)) % 4));
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

export async function encodeCode(p) {
  const json = new TextEncoder().encode(JSON.stringify(stripMedia(p)));
  return CODE_PREFIX + toB64u(await pipe(json, new CompressionStream('deflate-raw'), CODE_JSON_MAX));
}

/** The preset of a pasted code; throws when it is not one. A bomb stops at 64 KB of JSON. */
export async function decodeCode(text) {
  const s = String(text || '').trim();
  if (!s.startsWith(CODE_PREFIX)) throw new Error('not a preset code');
  const body = s.slice(CODE_PREFIX.length);
  if (!body) throw new Error('empty code');
  if (body.length > CODE_MAX) throw new Error('code is too long');
  if (!/^[A-Za-z0-9_-]+$/.test(body)) throw new Error('bad characters in the code');
  let raw;
  try { raw = fromB64u(body); } catch (_) { throw new Error('bad code'); }
  const json = await pipe(raw, new DecompressionStream('deflate-raw'), CODE_JSON_MAX);
  let o;
  try { o = JSON.parse(new TextDecoder().decode(json)); } catch (_) { throw new Error('bad code: not JSON'); }
  const p = validatePreset(o, { media: false });
  if (!p) throw new Error('not a preset');
  return p;
}

// ---- the file .efpreset: the preset and its pictures and videos as one text

const startsWith = (b, at, sig) => sig.every((x, i) => b[at + i] === x);
const ascii = (s) => [...s].map((c) => c.charCodeAt(0));

/** The mime type by the first bytes: png, jpeg, gif, webp, mp4, webm; '' for anything else. */
export function sniffMime(b) {
  if (!b || b.length < 12) return '';
  if (startsWith(b, 0, [0x89, 0x50, 0x4e, 0x47])) return 'image/png';
  if (startsWith(b, 0, [0xff, 0xd8, 0xff])) return 'image/jpeg';
  if (startsWith(b, 0, ascii('GIF8'))) return 'image/gif';
  if (startsWith(b, 0, ascii('RIFF')) && startsWith(b, 8, ascii('WEBP'))) return 'image/webp';
  if (startsWith(b, 4, ascii('ftyp'))) return 'video/mp4';
  if (startsWith(b, 0, [0x1a, 0x45, 0xdf, 0xa3])) return 'video/webm';
  return '';
}
/** 'image' | 'video' | '' by the first bytes. */
export function sniff(b) { return sniffMime(b).split('/')[0]; }

const tooBig = () => new Error('the files are too big (limit 25 MB)');

function checkMedia(p, media) {
  let total = 0;
  for (const id of mediaZones(p)) {
    const b = media && media[id];
    if (!b || !b.length) throw new Error('media missing for zone ' + id);
    total += b.length;
    if (total > FILE_MAX) throw tooBig();
    if (sniff(b) !== p.look.zones.zones[id].type) throw new Error('the file of zone ' + id + ' is not a ' + p.look.zones.zones[id].type + ' (signature)');
  }
}

/** The text of a .efpreset file: media is { zone: Uint8Array } for each picture or video zone of the preset. */
export function packFile(p, media) {
  checkMedia(p, media);
  const out = {};
  for (const id of mediaZones(p)) out[id] = { mime: sniffMime(media[id]), data: toB64(media[id]) };
  return JSON.stringify({ ...p, media: out });
}

function toB64(bytes) {
  let s = '';
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(s);
}

/** { preset, media } of the text of a file; throws on anything that does not fit. */
export function unpackFile(text) {
  if (typeof text !== 'string' || text.length > Math.ceil((FILE_MAX * 4) / 3) + 65536) throw tooBig();
  let o;
  try { o = JSON.parse(text); } catch (_) { throw new Error('not a preset file'); }
  const preset = validatePreset(o, { media: true });
  if (!preset) throw new Error('not a preset');
  const media = {};
  const given = isObj(o.media) ? o.media : {};
  for (const id of Object.keys(given)) if (!ZONE_IDS.includes(id)) throw new Error('unknown zone in the media: ' + id.slice(0, 12));
  for (const id of mediaZones(preset)) {
    const m = given[id];
    if (!isObj(m) || typeof m.data !== 'string') throw new Error('media missing for zone ' + id);
    let bytes;
    try { const bin = atob(m.data); bytes = new Uint8Array(bin.length); for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i); } catch (_) { throw new Error('bad media in zone ' + id); }
    media[id] = bytes;
  }
  checkMedia(preset, media);
  return { preset, media };
}

// ---- the own list (saved in the window's own storage by stores/presets.js)

function newId(list) {
  for (;;) {
    const id = Date.now().toString(36) + Math.random().toString(36).slice(2, 7);
    if (!list.some((e) => e.id === id)) return id;
  }
}

/** The list with one more preset; at most 20. */
export function addOwn(list, p) {
  if (list.length >= OWN_MAX) throw new Error('at most ' + OWN_MAX + ' presets (limit)');
  return [...list, { id: newId(list), preset: p }];
}
export function renameOwn(list, id, name) {
  return list.map((e) => (e.id === id ? { ...e, preset: { ...e.preset, name: cleanName(name) } } : e));
}
export function removeOwn(list, id) {
  return list.filter((e) => e.id !== id);
}

/** The own list from the saved text: entries that are not whole are left out, at most 20. */
export function readOwn(text) {
  let a;
  try { a = JSON.parse(text); } catch (_) { return []; }
  if (!Array.isArray(a)) return [];
  const out = [];
  for (const e of a) {
    if (!isObj(e) || typeof e.id !== 'string' || !/^[a-z0-9-]{1,24}$/i.test(e.id)) continue;
    if (out.some((x) => x.id === e.id)) continue;
    const preset = validatePreset(e.preset, { media: true });
    if (preset) out.push({ id: e.id, preset });
    if (out.length >= OWN_MAX) break;
  }
  return out;
}

/** "As it was": one step back. push() keeps the state before an apply (the last one only); undo() gives it back once. */
export function createHistory() {
  let held = null;
  return {
    push(s) { held = s; },
    canUndo() { return held !== null; },
    undo() { const s = held; held = null; return s; },
  };
}

// ---- built-in presets: combinations of the themes that are already in the app (no new themes)
const base = { skin: 'default', theme: 'system', accent: '', fx: true, msg: validLook(null), zones: validZones(null) };
const zoneOf = (o) => ({ type: 'theme', color: '#1a1a2e', name: '', scene: '', dim: 25, blur: 0, ...o });
const zonesWith = (all, extra = {}) => ({ ...validZones(null), zones: { ...validZones(null).zones, all: zoneOf(all) }, ...extra });
const builtin = (id, name, s) => ({ id, preset: makePreset(name, { ...base, ...s }) });

export const BUILTIN = [
  builtin('night-lamp', 'Night lamp', { skin: 'lamp', theme: 'dark', msg: { ...validLook(null), shape: 'round', op: 85 } }),
  builtin('cosmos-glass', 'Cosmos, glass', { skin: 'cosmos', theme: 'dark', zones: zonesWith({ type: 'scene', scene: 'galaxy', dim: 35 }, { float: true, winR: 16 }) }),
  builtin('forest-calm', 'Forest, calm', { skin: 'forest', theme: 'dark', msg: { ...validLook(null), shape: 'round', radius: 18 } }),
  builtin('sakura-soft', 'Sakura, soft', { skin: 'sakura', theme: 'light', msg: { ...validLook(null), shape: 'drop' } }),
  builtin('terminal', 'Terminal', { skin: 'term', theme: 'dark', msg: { ...validLook(null), font: 'mono', shape: 'cut' } }),
  builtin('sunset-glass', 'Sunset, glass', { skin: 'sunset', theme: 'dark', zones: zonesWith({ type: 'scene', scene: 'sea', dim: 30 }, { float: true }) }),
];
