import { writable, get } from 'svelte/store';
import { putBg, delBg, shrinkImage, keepStorage, videoVerdict, canPlayFile } from '../bgfiles.js';
import { SH } from '../shaders.js';
import { isOverlay } from '../look/overlay.js';

/**
 * The background of the windows: the whole window and three places (rail, list, chat), each with nothing of its own (the theme
 * draws), a colour, or a picture (the file lives in bgfiles.js, here only its name), the dimming and the blur; the density of the
 * panels over a background of the whole window, floating windows and their radius. localStorage, every field checked on read.
 */
export const ZONES_KEY = 'echofog.zones';
export const ZONE_IDS = ['all', 'rail', 'list', 'chat'];

const ZONE0 = { type: 'theme', color: '#1a1a2e', name: '', scene: '', dim: 25, blur: 0 };
export const ZONES_DEFAULT = {
  zones: { all: ZONE0, rail: ZONE0, list: ZONE0, chat: ZONE0 },
  paneOp: 55, paneBlur: 14, float: false, winR: 14, anim: true,
};

const int = (v, lo, hi) => Number.isInteger(v) && v >= lo && v <= hi;
const own = (o, k) => Object.prototype.hasOwnProperty.call(o, k);
const hexOf = (v) => (typeof v === 'string' && /^#[0-9a-f]{6}$/i.test(v) ? v.toLowerCase() : '');
const isObj = (v) => v && typeof v === 'object' && !Array.isArray(v);

function validZone(o) {
  const z = isObj(o) ? o : {};
  const known = ['color', 'image', 'video'].includes(z.type) || (z.type === 'scene' && typeof z.scene === 'string' && own(SH, z.scene));
  const type = known ? z.type : 'theme';
  return {
    type,
    color: hexOf(z.color) || ZONE0.color,
    name: (type === 'image' || type === 'video') && typeof z.name === 'string' ? z.name.slice(0, 60) : '',
    scene: type === 'scene' ? z.scene : '',
    dim: int(z.dim, 0, 80) ? z.dim : ZONE0.dim,
    blur: int(z.blur, 0, 30) ? z.blur : ZONE0.blur,
  };
}

/** A choice read from anywhere: each field that is wrong is the default of that field. */
export function validZones(v) {
  const o = isObj(v) ? v : {};
  const zs = isObj(o.zones) ? o.zones : {};
  const zones = {};
  for (const id of ZONE_IDS) zones[id] = validZone(own(zs, id) ? zs[id] : null);
  return {
    zones,
    paneOp: int(o.paneOp, 20, 100) ? o.paneOp : ZONES_DEFAULT.paneOp,
    paneBlur: int(o.paneBlur, 0, 30) ? o.paneBlur : ZONES_DEFAULT.paneBlur,
    float: typeof o.float === 'boolean' ? o.float : false,
    winR: int(o.winR, 0, 26) ? o.winR : ZONES_DEFAULT.winR,
    anim: typeof o.anim === 'boolean' ? o.anim : true,
  };
}

/** What goes on <html>. The panels turn see-through only over an own background of the whole window. */
export function zonesView(z) {
  const attrs = {};
  const vars = {};
  if (z.zones.all.type !== 'theme') {
    attrs['data-userbg'] = '';
    vars['--pane-op'] = String(z.paneOp);
    vars['--pane-blur'] = z.paneBlur + 'px';
  }
  if (z.float) {
    attrs['data-look-float'] = '';
    vars['--look-winr'] = z.winR + 'px';
  }
  return { attrs, vars };
}

/** The layer of one window, or null when the theme draws. The scale hides the soft edge a blur leaves. */
export function zoneStyle(zone) {
  if (!zone || zone.type === 'theme') return null;
  return { bg: zone.type === 'color' ? zone.color : '', dim: zone.dim / 100, blur: zone.blur, scale: 1 + zone.blur / 120 };
}

function load() {
  try { return validZones(JSON.parse(localStorage.getItem(ZONES_KEY) || '{}')); } catch (_) { return validZones(null); }
}

const base = writable(load());
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

export const zones = {
  subscribe: base.subscribe,
  set(v) { base.set(validZones(v)); },
  update(fn) { base.set(validZones(fn(get(base)))); },
};

let applied = [];
function paint(z) {
  try {
    const root = document.documentElement;
    for (const a of applied) { root.removeAttribute(a); root.style.removeProperty(a); }
    const { attrs, vars } = zonesView(z);
    for (const [k, v] of Object.entries(attrs)) root.setAttribute(k, v);
    for (const [k, v] of Object.entries(vars)) root.style.setProperty(k, v);
    applied = [...Object.keys(attrs), ...Object.keys(vars)];
  } catch (_) { /* no document */ }
}

base.subscribe((z) => {
  paint(z);
  try {
    if (isOverlay()) { /* a look of a group: not saved */ } else if (same(z, validZones(null))) localStorage.removeItem(ZONES_KEY);
    else localStorage.setItem(ZONES_KEY, JSON.stringify(z));
  } catch (_) { /* private mode */ }
});

/** Bumped when the file of a window changes, so that a layer reads it again. */
export const bgVersion = writable(0);
const bump = () => bgVersion.update((n) => n + 1);

const patch = (id, p) => zones.update((z) => ({ ...z, zones: { ...z.zones, [id]: { ...z.zones[id], ...p } } }));

export function setZonePart(id, p) { patch(id, p); }
export function setZoneColor(id, color) {
  patch(id, { type: 'color', color, name: '', scene: '' });
  delBg(id).catch(() => {}); // the old file goes with the choice
}

/** Puts a 3D scene on a window; the old file of the window is deleted. */
export function setZoneScene(id, scene) {
  if (!Object.prototype.hasOwnProperty.call(SH, scene)) return;
  patch(id, { type: 'scene', scene, name: '' });
  delBg(id).catch(() => {});
  bump();
}

/** Puts a picture on a window: made smaller, kept, the old file replaced. The choice is written only after the file is kept. */
export async function setZoneImage(id, file) {
  const blob = await shrinkImage(file);
  await putBg(id, blob);
  keepStorage();
  patch(id, { type: 'image', scene: '', name: String(file.name || '').slice(0, 60) });
  bump();
}

/** The window goes back to the theme and its file is deleted. */
export async function clearZone(id) {
  patch(id, { type: 'theme', name: '', scene: '' });
  try { await delBg(id); } catch (_) { /* nothing was kept */ }
  bump();
}

export function resetZones() {
  base.set(validZones(null));
  for (const id of ZONE_IDS) delBg(id).catch(() => {});
  bump();
}

/** Puts a video on a window (muted, in a loop). The file must be mp4 or webm, within the limit and playable here; it is copied as it is. */
export async function setZoneVideo(id, file) {
  const v = videoVerdict(file);
  if (v !== 'ok') throw new Error(v);
  if (!(await canPlayFile(file))) throw new Error('play');
  await putBg(id, file);
  keepStorage();
  patch(id, { type: 'video', scene: '', name: String(file.name || '').slice(0, 60) });
  bump();
}
