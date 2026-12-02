import { writable, get } from 'svelte/store';
import { setOverlay, isOverlay, setMediaOverlay } from '../look/overlay.js';
import { validatePreset, mediaZones, dropZones, stripMedia, stateOf, sniff, sniffMime, FILE_MAX } from '../look/presets.js';
import { bodyOf, parseGroupLook, mediaFromBytes, chooseLook, fidOk, lookFileName } from '../look/grouplook.js';
import { capture, writeState, saveImported } from './presets.js';
import { bgVersion } from './zones.js';

/**
 * The look of a group (PRESET-2-UI). The core keeps the preset and the id of the file that holds its media; this store reads them
 * (loadGroupLook), shows the look of the open group over the own one without saving it (syncGroupLook: the stores carry it while
 * look/overlay.js says "not saved", the own look is held aside and comes back), and lets whoever may manage the group publish or
 * withdraw one. Whatever is wrong with a look from the network is not an error on the screen: the member keeps the own look.
 *
 * Two methods of the bridge are asked of the core for the media: PutGroupLookFile(group, name, base64) -> fid and
 * GetGroupLookFile(group, fid) -> base64 of a file of this group. Without them the look goes and comes without pictures and videos.
 */
// the bridge is read directly (api.js pulls the i18n bundle, which the node tests cannot load); a missing method is a failed call
const App = new Proxy({}, { get: (_, name) => (...a) => {
  const f = typeof window !== 'undefined' && window.go && window.go.main && window.go.main.App && window.go.main.App[name];
  return typeof f === 'function' ? f(...a) : Promise.reject(new Error('no ' + String(name)));
} });
const SHOW_KEY = 'echofog.showGroupLooks';
function loadShow() {
  try { return localStorage.getItem(SHOW_KEY) !== 'off'; } catch (_) { return true; }
}
const sw = writable(loadShow());
/** "Show the looks of groups": on by default; only 'off' is stored. */
export const showGroupLooks = {
  subscribe: sw.subscribe,
  set: (v) => sw.set(v !== false && v !== 'off'),
  update(fn) { this.set(fn(get(sw))); },
};
sw.subscribe((on) => {
  try { if (on) localStorage.removeItem(SHOW_KEY); else localStorage.setItem(SHOW_KEY, 'off'); } catch (_) { /* private mode */ }
});

/** { groupId: { preset, media: { zone: Blob }, by, at, fid } | null } for the groups read so far */
export const groupLooks = writable({});

const b64ToBytes = (b64) => { const bin = atob(b64); const out = new Uint8Array(bin.length); for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i); return out; };
function bytesToB64(bytes) {
  let s = '';
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  return btoa(s);
}
const set = (groupId, entry) => groupLooks.update((m) => ({ ...m, [groupId]: entry }));

const retries = {};
function askAgain(groupId) {
  const n = retries[groupId] || 0;
  if (n >= 6) return;
  retries[groupId] = n + 1;
  const t = setTimeout(() => loadGroupLook(groupId), 3000 * 2 ** n);
  if (t && t.unref) t.unref();
}

/** Reads the look a group has from the core (and the file with its media). Never throws: any failure is "no look" or "no media". */
export async function loadGroupLook(groupId) {
  try {
    const dto = await App.GroupLook(groupId);
    let preset = parseGroupLook(dto && dto.preset);
    if (!preset) { set(groupId, null); return null; }
    let media = {};
    let pending = false;
    if (mediaZones(preset).length) {
      let bytes = null;
      if (dto.fid && fidOk(dto.fid)) {
        try {
          const b64 = await App.GetGroupLookFile(groupId, dto.fid);
          if (b64) bytes = b64ToBytes(b64);
          else pending = true; // the file has not come yet: the look shows without it and asks again
        } catch (_) { bytes = null; }
      }
      const r = mediaFromBytes(preset, bytes);
      preset = r.preset;
      for (const [zone, b] of Object.entries(r.media)) media[zone] = new Blob([b], { type: sniffMime(b) });
    }
    const entry = { preset, media, by: dto.by || '', at: dto.at || 0, fid: dto.fid || '', pending };
    set(groupId, entry);
    if (pending) askAgain(groupId);
    else delete retries[groupId];
    return entry;
  } catch (_) {
    set(groupId, null);
    return null;
  }
}

/**
 * Publishes a preset as the look of a group. `media` is { zone: Uint8Array } for the picture or video zone. The core takes one file for a
 * look, so a look has at most one such zone; the file goes into the files of the group as group-look.<ext> (at most 25 MB, a picture or a
 * video by its first bytes, all checked before anything is sent). If the core cannot take the file, the look goes without media.
 */
export async function publishGroupLook(groupId, preset, media = {}) {
  let p = validatePreset(preset, { media: true });
  if (!p) throw new Error('not a preset');
  let fid = '';
  const zs = mediaZones(p);
  if (zs.length > 1) throw new Error('a look of a group has one picture or video, not ' + zs.length);
  if (zs.length) {
    const bytes = media && media[zs[0]];
    if (!bytes || !bytes.length) throw new Error('media missing for zone ' + zs[0]);
    if (bytes.length > FILE_MAX) throw new Error('the file is too big (limit 25 MB)');
    if (sniff(bytes) !== p.look.zones.zones[zs[0]].type) throw new Error('the file is not a ' + p.look.zones.zones[zs[0]].type + ' (signature)');
    try {
      fid = await App.PutGroupLookFile(groupId, lookFileName(bytes), bytesToB64(bytes));
      if (!fid || !fidOk(fid)) throw new Error('bad fid');
    } catch (_) {
      p = stripMedia(p);
      fid = '';
    }
  }
  await App.SetGroupLook(groupId, bodyOf(p), fid);
}

/** Takes the look of a group away. */
export function withdrawGroupLook(groupId) {
  return App.SetGroupLook(groupId, '', '');
}

/** Saves the look of a group as an own preset (with its media). */
export async function saveGroupLookToSelf(groupId) {
  const e = get(groupLooks)[groupId];
  if (!e || !e.preset) throw new Error('the group has no look');
  const blobs = e.media || {};
  const keep = dropZones(e.preset, mediaZones(e.preset).filter((z) => !blobs[z]));
  return saveImported({ preset: keep, blobs });
}

// ---- showing it: the own look is held aside while a group's look is in force
let current = null; // { entry } while a group look is shown
let own = null;
let shownGroup = ''; // the group whose look is shown or was asked to be set aside
let released = ''; // the group whose look the member set aside to edit the own one, until the group is left

/** True while a group look is in force: the panel "Appearance" takes no edits then (they would be lost) and offers "Change my own". */
export const groupLookActive = writable(false);

async function enter(entry) {
  if (!current) own = capture();
  setOverlay(true);
  setMediaOverlay(entry.media);
  writeState(stateOf(entry.preset));
  current = { entry };
  groupLookActive.set(true);
}
async function leave() {
  setMediaOverlay({});
  setOverlay(false);
  if (own) writeState(own);
  own = null;
  current = null;
  groupLookActive.set(false);
  bgVersion.update((n) => n + 1);
}

/** Shows the look of the open group (its groupId; '' outside a group) or brings the own look back: 'applied' | 'left' | 'same'. */
export async function syncGroupLook(openGroupId) {
  if (released && released !== openGroupId) released = '';
  shownGroup = openGroupId || '';
  const target = chooseLook({ groupId: released === openGroupId ? '' : openGroupId, enabled: get(showGroupLooks), looks: get(groupLooks) });
  if (!target) {
    if (!current) return 'same';
    await leave();
    return 'left';
  }
  if (current && current.entry === target) return 'same';
  await enter(target);
  return 'applied';
}

/** "Change my own": sets the group look aside until this group is left; the edits then go to the own look. */
export async function editOwnLook() {
  if (!current) return;
  released = shownGroup;
  await leave();
}

export const groupLookShown = () => !!current;
export { isOverlay };
