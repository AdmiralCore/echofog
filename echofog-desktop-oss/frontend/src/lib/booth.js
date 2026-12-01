// The photo booth of a call (MSG-BOOTH-1, docs/protocol/v2/photobooth.md): the pure part. The picture is made on this device
// from the tiles this screen shows; the room is told first (the core asks the room's switch and the rate), and what the
// room is told is only "a snapshot of N tiles". The frame holds nothing but a whitelist of fields.

/** At most this many tiles in a snapshot, each TILE_W x TILE_H, in at most MAX_COLS columns. */
export const MAX_TILES = 36;
export const TILE_W = 320;
export const TILE_H = 180;
export const MAX_COLS = 6;
/** One snapshot in this many milliseconds from this screen (the core and every receiver hold the same limit). */
export const HOLD_MS = 10000;
/** The frame's fields: nothing else is ever drawn into it. */
export const FRAME_FIELDS = ['title', 'subtitle', 'accent', 'date'];

const TEXT_MAX = 40;
const DEFAULT_ACCENT = '#7c5cff';
const GAP = 8;
const PAD = 24;
const HEAD = 56;
/** What counts as a tile of the stage: a participant's tile or a stream's frame. */
const TILE_SELECTOR = '.tile, .vframe';

/** The key of a participant's camera on its tile (data-stream): the MediaStream's id. A camera is a
 *  MediaStream, which has an id and no streamId (FREEZE-3c G3). '' when there is no camera. */
export function cameraKey(camera) {
  return camera && typeof camera.id === 'string' ? camera.id : '';
}

const cleanText = (v) => (typeof v === 'string' ? v.replace(/[\u0000-\u001f\u007f]/g, ' ').replace(/\s+/g, ' ').trim().slice(0, TEXT_MAX) : '');

/** The frame of the picture, from the whitelist only: title, subtitle, accent (#rrggbb) and date. */
export function frameFrom(raw) {
  const src = raw && typeof raw === 'object' ? raw : {};
  const accent = typeof src.accent === 'string' && /^#[0-9a-fA-F]{6}$/.test(src.accent) ? src.accent : DEFAULT_ACCENT;
  return { title: cleanText(src.title), subtitle: cleanText(src.subtitle), accent, date: cleanText(src.date) };
}

/** The grid of n tiles (1 to 36): columns, rows and the size of the picture with its frame. */
export function gridFor(n) {
  const count = Math.min(MAX_TILES, Math.max(1, Math.floor(Number(n) || 1)));
  const cols = Math.min(MAX_COLS, Math.ceil(Math.sqrt(count)));
  const rows = Math.ceil(count / cols);
  return { count, cols, rows, width: cols * TILE_W + (cols - 1) * GAP + 2 * PAD, height: rows * TILE_H + (rows - 1) * GAP + 2 * PAD + HEAD };
}

/**
 * The tiles of the stage that are on the screen now, at most 36: a tile with no size is not drawn, and a tile inside
 * another tile is taken once (with the outer one).
 */
export function visibleTiles(root, max = MAX_TILES) {
  if (!root || typeof root.querySelectorAll !== 'function') return [];
  const seen = Array.from(root.querySelectorAll(TILE_SELECTOR)).filter((el) => {
    const r = el.getBoundingClientRect?.();
    return !!r && r.width > 0 && r.height > 0;
  });
  const outer = seen.filter((el) => !seen.some((o) => o !== el && typeof o.contains === 'function' && o.contains(el)));
  // the tile's key is its stream ID: the picture comes from the snapshot service, never from the video element
  return outer.slice(0, Math.min(max, MAX_TILES)).map((el) => ({ el, key: el.dataset?.stream || '' }));
}

/** The part of a source that fills the tile without stretching it (cover). */
function cover(sw, sh) {
  const want = TILE_W / TILE_H;
  if (sw / sh > want) {
    const w = sh * want;
    return { sx: (sw - w) / 2, sy: 0, sw: w, sh };
  }
  const h = sw / want;
  return { sx: 0, sy: (sh - h) / 2, sw, sh: h };
}

/**
 * Draws the snapshot on a canvas and returns the PNG as base64 without the prefix. Only the frame's own texts are drawn:
 * no name, no ID, no label of a tile. A tile whose picture is not ready is left as a plain tinted tile.
 */
export async function renderFrame(tiles, frame, { canvas, snaps } = {}) {
  const f = frameFrom(frame);
  const g = gridFor(tiles.length);
  const cv = canvas || document.createElement('canvas');
  cv.width = g.width;
  cv.height = g.height;
  const ctx = cv.getContext('2d');
  ctx.fillStyle = '#101216';
  ctx.fillRect(0, 0, g.width, g.height);
  ctx.fillStyle = f.accent;
  ctx.fillRect(0, 0, g.width, 6);
  ctx.textBaseline = 'middle';
  ctx.textAlign = 'left';
  ctx.fillStyle = '#ffffff';
  ctx.font = '600 22px sans-serif';
  if (f.title) ctx.fillText(f.title, PAD, PAD + 12);
  ctx.font = '14px sans-serif';
  ctx.fillStyle = '#b8bcc6';
  if (f.subtitle) ctx.fillText(f.subtitle, PAD, PAD + 38);
  if (f.date) {
    ctx.textAlign = 'right';
    ctx.fillText(f.date, g.width - PAD, PAD + 12);
  }
  // each tile's picture is one frame from the snapshot service (STREAM-FREEZE-3); a frame that is not there
  // leaves the tile a plain one
  for (let i = 0; i < Math.min(tiles.length, g.count); i++) {
    const tile = tiles[i];
    const x = PAD + (i % g.cols) * (TILE_W + GAP);
    const y = PAD + HEAD + Math.floor(i / g.cols) * (TILE_H + GAP);
    ctx.fillStyle = '#1b1f27';
    ctx.fillRect(x, y, TILE_W, TILE_H);
    const pic = snaps && tile.key ? await snaps.get(tile.key).catch(() => null) : null;
    if (pic && pic.width > 0 && pic.height > 0) {
      const c = cover(pic.width, pic.height);
      try { ctx.drawImage(pic, c.sx, c.sy, c.sw, c.sh, x, y, TILE_W, TILE_H); } catch (_) { /* a frame that cannot be read stays a plain tile */ }
    }
  }
  return cv.toDataURL('image/png').split(',')[1] || '';
}

/** The items of the "More" menu: the booth while the room allows it, and the room's switch (the core refuses a plain member). */
export function boothMenuItems({ isRoom, inCall, switches, t }) {
  if (!isRoom || !inCall) return [];
  const off = switches && switches.snap === false;
  return [
    ...(off ? [] : [{ id: 'booth:take', icon: 'camera', label: t('booth.take') }]),
    { id: 'sw:snap', icon: 'camera', label: off ? t('booth.roomOn') : t('booth.roomOff') },
  ];
}

/** The core's words turned into the screen's. */
export function boothRefusal(message, t) {
  const m = String(message || '').toLowerCase();
  if (m.includes('photo booth is off')) return t('booth.err.off');
  if (m.includes('too many events') || m.includes('too fast')) return t('booth.err.fast');
  if (m.includes('only in the call of a group')) return t('booth.err.group');
  return t('booth.err.other');
}

/** What the others are told: somebody took a snapshot of n tiles. Never a picture. */
export function noteText(ev, name, t) {
  return t('booth.note', { name: name || '', n: ev.tiles });
}

/**
 * The flow of one snapshot, with its parts handed in: ask the room first (the core refuses when the booth is off), then
 * make the picture, then have the node save it. A refusal at any step leaves nothing behind.
 */
export function createBoothFlow({ app, render, tilesOf, now }) {
  let lastAt = -Infinity;
  return {
    async take({ group, room, callId, root, frame }) {
      const tiles = tilesOf(root);
      if (!tiles.length) return { error: 'booth: nothing to photograph' };
      if (now() - lastAt < HOLD_MS) return { error: 'booth: too fast' };
      try {
        await app.BoothSnap(group, room, callId, tiles.length);
      } catch (err) {
        return { error: (err && (err.message || String(err))) || '' };
      }
      lastAt = now();
      try {
        const png = await render(tiles, frame);
        const path = await app.BoothSavePNG(png);
        return { path, dataUrl: 'data:image/png;base64,' + png, tiles: tiles.length };
      } catch (err) {
        return { error: (err && (err.message || String(err))) || '' };
      }
    },
    send: (target, path) => app.SendBoothToChat(target.kind, target.id, path),
    export: (path) => app.ExportBooth(path),
    async discard(path) {
      try { await app.DiscardBooth(path); } catch (_) { /* already gone */ }
    },
  };
}
