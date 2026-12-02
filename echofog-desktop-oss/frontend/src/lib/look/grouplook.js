// The look of a group (PRESET-2-UI), pure. The core keeps a preset (a text up to 32 KiB) and the id of a file of the group that holds its
// pictures and videos; it reads none of it. Everything that arrives from the network is read here, through validatePreset, and whatever
// is wrong is not an error on the screen: the member simply keeps the own look (or the look without that picture).
import { validatePreset, mediaZones, dropZones, unpackFile, sniff, stripMedia } from './presets.js';

export const GROUP_LOOK_MAX = 32 * 1024; // the limit of the core for the body of a preset

const bytesOf = (s) => new TextEncoder().encode(s).length;

/** The fid the core takes: empty, or 32 hex (16 bytes). */
export function fidOk(fid) {
  return typeof fid === 'string' && (fid === '' || /^[0-9a-f]{32}$/.test(fid));
}

/** The text to publish for a preset: its clean form; throws when the text is over the limit of the core. */
export function bodyOf(preset) {
  const raw = JSON.stringify(preset);
  if (bytesOf(raw) > GROUP_LOOK_MAX) throw new Error('the look is too big to publish (limit 32 KiB)');
  const clean = validatePreset(preset, { media: true });
  if (!clean) throw new Error('not a preset');
  return JSON.stringify(clean);
}

/** The preset of a published text, or null for anything that is not one (not JSON, over the limit, another version, no look). */
export function parseGroupLook(text) {
  if (typeof text !== 'string' || !text || bytesOf(text) > GROUP_LOOK_MAX) return null;
  let o;
  try { o = JSON.parse(text); } catch (_) { return null; }
  return validatePreset(o, { media: true });
}

/**
 * The preset with its media taken from the text of a group file. Never throws. A zone keeps its picture or video only when the file has
 * bytes for it whose first bytes say the very kind the preset names (checked again here, over the file's own checks) and the file is
 * within the size limit; any other zone goes back to the theme.
 */
export function mediaFromFile(preset, fileText) {
  const zs = mediaZones(preset);
  if (!zs.length) return { preset, media: {} };
  let found = {};
  try { if (typeof fileText === 'string') found = unpackFile(fileText).media; } catch (_) { found = {}; }
  const media = {};
  const lost = [];
  for (const id of zs) {
    const b = found[id];
    if (b && b.length && sniff(b) === preset.look.zones.zones[id].type) media[id] = b;
    else lost.push(id);
  }
  return { preset: dropZones(preset, lost), media };
}

/** The look to show: the open group's, when the switch is on and the group has one; else nothing (the own look). */
export function chooseLook({ groupId, enabled, looks }) {
  if (!enabled || !groupId || !looks) return null;
  const e = looks[groupId];
  return e && e.preset ? e : null;
}

export { stripMedia };
