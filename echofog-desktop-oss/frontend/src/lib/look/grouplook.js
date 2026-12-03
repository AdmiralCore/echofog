// The look of a group (PRESET-2-UI), pure. The core keeps a preset (a text up to 32 KiB) and the id of a file of the group that holds its
// pictures and videos; it reads none of it. Everything that arrives from the network is read here, through validatePreset, and whatever
// is wrong is not an error on the screen: the member simply keeps the own look (or the look without that picture).
import { validatePreset, mediaZones, dropZones, sniff, sniffMime, stripMedia, FILE_MAX } from './presets.js';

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

/** The extension of the name a look file is published under, by the first bytes ('' for anything that is not a picture or a video). */
export function lookFileExt(bytes) {
  return { 'image/png': 'png', 'image/jpeg': 'jpg', 'image/gif': 'gif', 'image/webp': 'webp', 'video/mp4': 'mp4', 'video/webm': 'webm' }[sniffMime(bytes)] || '';
}
/** The name of the file of a group look: always group-look.<ext>; the core puts 12 hex and a dash before it. */
export const lookFileName = (bytes) => 'group-look.' + (lookFileExt(bytes) || 'bin');

/**
 * Is this the attachment of a group look? The file goes as an ordinary attachment of the main channel (the wire has no other kind), and
 * the core names it <12 hex>-group-look.<ext>; the screens do not show such an attachment in the feed, the files of a group or the search.
 * A plain group-look.png (no 12 hex before it) is somebody's own file and is shown.
 */
export const isLookFile = (name) => typeof name === 'string' && /^[0-9a-f]{12}-group-look\.(png|jpg|gif|webp|mp4|webm)$/.test(name);

/** The messages a screen shows: those whose attachment is not a look file. */
/**
 * Does this message carry the file of a group look? The core marks it (`silent`, set by PutGroupLookFile; it does not move the chat row
 * or count as unread). The name <12 hex>-group-look.<ext> is the fallback for a message with no mark; `silent: false` is a plain message.
 */
export const hasLookFile = (m) => {
  if (!m) return false;
  if (typeof m.silent === 'boolean') return m.silent && !!m.file;
  return !!(m.file && isLookFile(m.file.name));
};
/** The messages a screen shows: a message already read by norm() carries `lookFile`; any other is looked at as it is. */
export const withoutLookFiles = (list) => list.filter((m) => !(typeof (m && m.lookFile) === 'boolean' ? m.lookFile : hasLookFile(m)));

/** The one zone of a preset that has a picture or a video (the group look has one file): the first in the order of the zones, or ''. */
export const mediaZoneOf = (preset) => mediaZones(preset)[0] || '';

/**
 * The preset with its media taken from the bytes of the file of a group. Never throws. The file belongs to the first picture/video zone
 * only; it is kept only if it is not empty, within the size limit and the first bytes say the very kind the preset names (checked again
 * here, over the checks of the core); every other media zone goes back to the theme.
 */
export function mediaFromBytes(preset, bytes) {
  const zs = mediaZones(preset);
  if (!zs.length) return { preset, media: {} };
  const id = zs[0];
  const ok = bytes instanceof Uint8Array && bytes.length > 0 && bytes.length <= FILE_MAX && sniff(bytes) === preset.look.zones.zones[id].type;
  return ok ? { preset: dropZones(preset, zs.slice(1)), media: { [id]: bytes } } : { preset: dropZones(preset, zs), media: {} };
}

/** The look to show: the open group's, when the switch is on and the group has one; else nothing (the own look). */
export function chooseLook({ groupId, enabled, looks }) {
  if (!enabled || !groupId || !looks) return null;
  const e = looks[groupId];
  return e && e.preset ? e : null;
}

export { stripMedia };
