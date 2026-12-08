import { writable, get } from 'svelte/store';
import { skin } from './skin.js';
import { theme } from './theme.js';
import { accent } from './accent.js';
import { fxSwitch } from './fx.js';
import { look, refreshLook } from './look.js';
import { zones, bgVersion, ZONE_IDS } from './zones.js';
import { putBg, getBg, delBg, keepStorage, shrinkImage, canPlayFile } from '../bgfiles.js';
import {
  makePreset, stateOf, mediaZones, stripMedia, dropZones, validatePreset, readOwn, addOwn, renameOwn, removeOwn, createHistory,
  encodeCode, decodeCode, packFile, unpackFile, sniffMime, BUILTIN,
} from '../look/presets.js';

/**
 * The presets of the look (PRESET-1): the list of own ones (localStorage, without media; the pictures and videos of a preset live in
 * the window's own storage of backgrounds under the key "preset.<id>.<zone>"), applying one, and one step back ("as it was").
 * The pure parts - the schema, the code, the file - are in look/presets.js.
 */
export const PRESETS_KEY = 'echofog.presets';
const mediaKey = (id, zone) => 'preset.' + id + '.' + zone;

function load() {
  try { return readOwn(localStorage.getItem(PRESETS_KEY) || '[]'); } catch (_) { return []; }
}
export const ownPresets = writable(load());
ownPresets.subscribe((l) => {
  try {
    if (l.length) localStorage.setItem(PRESETS_KEY, JSON.stringify(l));
    else localStorage.removeItem(PRESETS_KEY);
  } catch (_) { /* private mode */ }
});

const history = createHistory();
export const canUndo = writable(false);

/** The state of the stores now, as the schema takes it. */
export function capture() {
  return { skin: get(skin), theme: get(theme), accent: get(accent), fx: get(fxSwitch), msg: get(look), zones: get(zones) };
}

const bump = () => bgVersion.update((n) => n + 1);

async function blobsOf(state) {
  const out = {};
  for (const id of ZONE_IDS) {
    const t = state.zones.zones[id].type;
    if (t === 'image' || t === 'video') { const b = await getBg(id); if (b) out[id] = b; }
  }
  return out;
}

export function writeState(state) {
  skin.set(state.skin);
  theme.set(state.theme);
  accent.set(state.accent);
  fxSwitch.set(state.fx);
  look.set(state.msg);
  zones.set(state.zones);
  bump();
  setTimeout(refreshLook, 0);
}

/**
 * Applies a preset at once. `source(zone)` gives the file of a picture or video zone (a Blob) or nothing; a zone with no file goes back
 * to the theme. The state before is kept for "as it was" (the files of the windows too).
 */
export async function applyPreset(preset, source = async () => null) {
  const before = capture();
  const held = { state: before, blobs: await blobsOf(before) };
  const p = validatePreset(preset, { media: true });
  if (!p) throw new Error('not a preset');
  const state = stateOf(p);
  const zs = { ...state.zones, zones: { ...state.zones.zones } };
  for (const id of ZONE_IDS) {
    if (mediaZones(p).includes(id)) {
      const b = await source(id);
      if (b) { await putBg(id, b); keepStorage(); continue; }
      zs.zones[id] = { ...zs.zones[id], type: 'theme', name: '', scene: '' };
    }
    try { await delBg(id); } catch (_) { /* nothing was kept */ }
  }
  history.push(held);
  canUndo.set(true);
  writeState({ ...state, zones: zs });
}

/** "As it was": the state before the last apply, files of the windows included. One step. */
export async function undoApply() {
  const held = history.undo();
  canUndo.set(history.canUndo());
  if (!held) return false;
  for (const id of ZONE_IDS) {
    try { if (held.blobs[id]) await putBg(id, held.blobs[id]); else await delBg(id); } catch (_) { /* gone */ }
  }
  writeState(held.state);
  return true;
}

export const applyOwn = (entry) => applyPreset(entry.preset, (zone) => getBg(mediaKey(entry.id, zone)));
export const applyBuiltin = (entry) => applyPreset(entry.preset);

/** Saves the look now under a name. A picture or video zone whose file cannot be read goes back to the theme in the saved copy. */
export async function saveCurrent(name) {
  let p = makePreset(name, capture());
  const blobs = {};
  for (const id of mediaZones(p)) { const b = await getBg(id); if (b) blobs[id] = b; }
  p = dropZones(p, mediaZones(p).filter((id) => !blobs[id]));
  const list = addOwn(get(ownPresets), p);
  const entry = list[list.length - 1];
  for (const id of mediaZones(p)) await putBg(mediaKey(entry.id, id), blobs[id]);
  ownPresets.set(list);
  return entry;
}

export function renamePreset(id, name) { ownPresets.update((l) => renameOwn(l, id, name)); }
export async function deletePreset(id) {
  const e = get(ownPresets).find((x) => x.id === id);
  ownPresets.update((l) => removeOwn(l, id));
  if (e) for (const z of mediaZones(e.preset)) { try { await delBg(mediaKey(id, z)); } catch (_) { /* gone */ } }
}

// ---- export and import
export const codeOf = (preset) => encodeCode(preset);
export const importCode = (text) => decodeCode(text);

/** The text of a .efpreset file of an own preset, with its files. */
export async function fileTextOf(entry) {
  const media = {};
  for (const z of mediaZones(entry.preset)) {
    const b = await getBg(mediaKey(entry.id, z));
    if (!b) throw new Error('media missing for zone ' + z);
    media[z] = new Uint8Array(await b.arrayBuffer());
  }
  return packFile(entry.preset, media);
}

/** The kept pictures and videos of an own preset as { zone: Uint8Array } (throws when one is gone). */
export async function mediaOf(entry) {
  const media = {};
  for (const z of mediaZones(entry.preset)) {
    const b = await getBg(mediaKey(entry.id, z));
    if (!b) throw new Error('media missing for zone ' + z);
    media[z] = new Uint8Array(await b.arrayBuffer());
  }
  return media;
}

/** { preset, source } of a chosen file; the files stay in memory until the preset is applied or saved. */
export async function importFile(file) {
  const { preset, media } = unpackFile(await file.text());
  const blobs = {};
  for (const z of mediaZones(preset)) {
    let b = new Blob([media[z]], { type: sniffMime(media[z]) });
    if (preset.look.zones.zones[z].type === 'image') b = await shrinkImage(b);
    else if (!(await canPlayFile(b))) b = null;
    if (b) blobs[z] = b;
  }
  return { preset, source: async (zone) => blobs[zone] || null, blobs };
}

/** Saves an imported preset into the own list (with the files it brought). */
export async function saveImported(imp) {
  let p = imp.preset;
  p = dropZones(p, mediaZones(p).filter((z) => !imp.blobs[z]));
  const list = addOwn(get(ownPresets), p);
  const entry = list[list.length - 1];
  for (const z of mediaZones(p)) await putBg(mediaKey(entry.id, z), imp.blobs[z]);
  ownPresets.set(list);
  return entry;
}

export { BUILTIN, stripMedia };
