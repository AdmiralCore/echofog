// The overlay over a stream: scrawls (docs/protocol/v2/call-scrawls.md) and running comments
// (docs/protocol/v2/call-danmaku.md). Everything here is pure, so it can be tested without a browser;
// the component only draws what these functions say.

/** The grid of a video frame: x and y are 0..FRAME_GRID, a fraction of the picture, not of the window. */
export const FRAME_GRID = 4095;

/** The community palette of doodles.md §2, by index. */
export const PALETTE = ['#1b1b1f', '#ffffff', '#e5484d', '#f5a524', '#f2d14e', '#ec4899', '#2f6fed', '#8b5cf6', '#0ea5a4', '#65a30d', '#a16207', '#6b7280'];

/** The player's HUD at the top of a stream (title, LIVE, buttons) is about this tall: the tracks start below it. */
export const HUD_TOP = 44;

/** What a screen draws at once: segments of scrawls (all senders), and running comments. */
export const SCRAWL_MAX = 400;
export const DANMAKU_MAX = 12;

/** A scrawl lives three seconds and fades in the last 600 ms; a still view does not fade. */
export const SCRAWL_LIFE_MS = 3000;
const SCRAWL_FADE_MS = 600;

/** The video frame inside a box: the box without the black bars (object-fit: contain). */
export function frameRect(boxW, boxH, vidW, vidH) {
  if (!(boxW > 0) || !(boxH > 0)) return { x: 0, y: 0, w: 0, h: 0 };
  const vw = vidW > 0 && vidH > 0 ? vidW : 16;
  const vh = vidW > 0 && vidH > 0 ? vidH : 9;
  const scale = Math.min(boxW / vw, boxH / vh);
  const w = vw * scale;
  const h = vh * scale;
  return { x: (boxW - w) / 2, y: (boxH - h) / 2, w, h };
}

/** A pointer position in the box as a place in the frame (0..FRAME_GRID), or null on a black bar. */
export function pointToFrame(px, py, rect) {
  if (!rect || !(rect.w > 0) || !(rect.h > 0)) return null;
  if (px < rect.x || py < rect.y || px > rect.x + rect.w || py > rect.y + rect.h) return null;
  return {
    x: Math.round(((px - rect.x) / rect.w) * FRAME_GRID),
    y: Math.round(((py - rect.y) / rect.h) * FRAME_GRID),
  };
}

/** A place in the frame as a position in the box. */
export function frameToPoint(fx, fy, rect) {
  return { px: rect.x + (fx / FRAME_GRID) * rect.w, py: rect.y + (fy / FRAME_GRID) * rect.h };
}

/** The colour index of a person, 2..11, from the node ID in hex: the rule of call-scrawls.md §4 (FNV-1a, 32 bits). */
export function personColor(nodeHex) {
  if (typeof nodeHex !== 'string' || nodeHex.length < 2 || nodeHex.length % 2 || /[^0-9a-fA-F]/.test(nodeHex)) return 2;
  let h = 2166136261;
  for (let i = 0; i + 1 < nodeHex.length && i < 64; i += 2) {
    h = Math.imul(h ^ parseInt(nodeHex.slice(i, i + 2), 16), 16777619) >>> 0;
  }
  return 2 + (h % 10);
}

export const colorCss = (index) => PALETTE[index] || PALETTE[2];

/** How opaque a segment is `ageMs` after it arrived. */
export function segmentAlpha(ageMs, still = false) {
  if (ageMs >= SCRAWL_LIFE_MS || ageMs < 0) return 0;
  if (still || ageMs < SCRAWL_LIFE_MS - SCRAWL_FADE_MS) return 1;
  return (SCRAWL_LIFE_MS - ageMs) / SCRAWL_FADE_MS;
}

/** The points of a segment to draw `ageMs` after it arrived: by their own time, or all at once when still. */
export function visiblePoints(seg, ageMs, still = false) {
  if (still) return seg.points;
  return seg.points.filter((p) => p.t <= ageMs);
}

/** A comment crosses the frame in this many seconds: longer text goes faster (call-danmaku.md §3). */
export function crossingSeconds(length) {
  const n = Math.min(60, Math.max(1, length | 0));
  return 9 - 0.06 * n;
}

/**
 * The tracks of running comments over a frame of the given size. `place` gives a comment a track, a speed
 * and a start, or null when no track is free: a comment never overlaps another, and one that finds no
 * room is dropped, not queued (call-danmaku.md §3).
 */
export function createLanes(frameW, frameH, laneH = 28, { top = 0 } = {}) {
  const count = Math.max(1, Math.floor((frameH * 0.8 - top) / laneH));
  const last = new Array(count).fill(null);
  return {
    count,
    laneH,
    /** where track `lane` starts, from the top of the frame (below the player's HUD when `top` is set) */
    top: (lane) => top + lane * laneH,
    place({ width, length, now }) {
      const duration = crossingSeconds(length);
      const speed = (frameW + width) / duration;
      for (let lane = 0; lane < count; lane++) {
        const prev = last[lane];
        if (prev) {
          const entered = prev.start + (prev.width / prev.speed) * 1000;
          if (now < entered) continue;
          if (speed > prev.speed) {
            const exit = prev.start + ((frameW + prev.width) / prev.speed) * 1000;
            if ((exit - now) / 1000 > frameW / speed) continue; // it would catch the one in front
          }
        }
        last[lane] = { start: now, width, speed };
        return { lane, speed, startMs: now, duration, y: top + lane * laneH };
      }
      return null;
    },
  };
}

/** The look of a tone (tones.md) as CSS properties; an unknown tone changes nothing. */
const TONE_STYLE = {
  whisper: { fontSize: '0.85em', opacity: '0.6' },
  shout: { fontSize: '1.25em', fontWeight: '800' },
  cry: { color: '#8ab4ff' },
  sad: { color: '#9aa0a6', opacity: '0.85' },
  scared: { color: '#e8e8f0', opacity: '0.75', letterSpacing: '-0.02em' },
  joy: { color: '#ffd166' },
  sarcasm: { fontStyle: 'italic' },
  love: { color: '#ff8fb8' },
  mystic: { textShadow: '0 0 8px #b388ff' },
};

export function toneStyle(tone) {
  return Object.prototype.hasOwnProperty.call(TONE_STYLE, tone) ? { ...TONE_STYLE[tone] } : {};
}

// a comment is one line of plain text: no control character, no line separator, no bidirectional override
const BAD_CHARS = new RegExp('[\u0000-\u001f\u007f-\u009f\u2028\u2029\u202a-\u202e\u2066-\u2069]');

/** The text of a comment trimmed, or null when it is not one: 1..60 characters on one line. */
export function validComment(text) {
  if (typeof text !== 'string') return null;
  const t = text.trim();
  if (!t || Array.from(t).length > 60 || BAD_CHARS.test(t) || !showsSomething(t)) return null;
  return t;
}

/** In a still view the latest three comments, each for four seconds. */
export function stillComments(list, now) {
  return list.filter((c) => now - c.at >= 0 && now - c.at < 4000).slice(-3);
}

/** A still view: the system asks for reduced motion, or the user turned motion off in the app. */
export function overlayStill(systemReduced, userReduced) {
  return !!(systemReduced || userReduced);
}

const ZWJ = String.fromCodePoint(0x200d);
const MAX_MARKS = 2;

/** How a throw is shown (MSG-FUN-7, call-events.md §9): it flies, or under reduced motion it is a still picture. */
export function throwMotion(systemReduced, userReduced) {
  return overlayStill(systemReduced, userReduced) ? 'still' : 'fly';
}

/** How a hit avatar shows it: it shakes, or under reduced motion a ring says where it landed. */
export function tileHitMode(systemReduced, userReduced) {
  return overlayStill(systemReduced, userReduced) ? 'ring' : 'shake';
}

/** Where a projectile starts and ends in a box: the bottom left to the tile (the centre of the box without one). */
export function throwPose(box, tile) {
  return {
    x0: Math.round(box.width * 0.06),
    y0: Math.round(box.height * 0.9),
    x1: tile ? Math.round(tile.left - box.left + tile.width / 2) : Math.round(box.width / 2),
    y1: tile ? Math.round(tile.top - box.top + tile.height / 2) : Math.round(box.height / 2),
  };
}

/** What the overlay does under reduced motion: scrawls whole at once, comments as still lines. */
export function overlayModes(still) {
  return still ? { scrawl: 'whole', comments: 'lines' } : { scrawl: 'timed', comments: 'run' };
}

// a comment shows something: no invisible formatting (the emoji joiner excepted), no tower of marks, not marks only
function showsSomething(t) {
  let marks = 0;
  let visible = false;
  for (const c of Array.from(t)) {
    if (/\p{Cf}/u.test(c) && c !== ZWJ) return false;
    if (/\p{Mn}|\p{Me}/u.test(c)) {
      if (++marks > MAX_MARKS) return false;
      continue;
    }
    marks = 0;
    if (c !== ZWJ && !/\s/u.test(c)) visible = true;
  }
  return visible;
}

// ---- the look of tones and strokes (STREAM-FX-1): what the client draws; the wire is unchanged --------------

/** The animation class of a tone's comment (its keyframes are in StageOverlay.svelte, transform and opacity only). */
const TONE_FX = {
  joy: 'fx-joy', shout: 'fx-shout', cry: 'fx-cry', sad: 'fx-sad', scared: 'fx-scared',
  whisper: 'fx-whisper', sarcasm: 'fx-sarcasm', love: 'fx-love', mystic: 'fx-mystic',
};

/** The effect class of a tone; an unknown tone has none. */
export function toneEffect(tone) {
  return Object.prototype.hasOwnProperty.call(TONE_FX, tone) ? TONE_FX[tone] : '';
}

const graphemer = typeof Intl !== 'undefined' && Intl.Segmenter ? new Intl.Segmenter(undefined, { granularity: 'grapheme' }) : null;

/** The text as graphemes (an emoji or a letter with its mark is one piece), so the letters can be animated apart. */
export function splitGraphemes(text) {
  if (typeof text !== 'string' || !text) return [];
  if (graphemer) return Array.from(graphemer.segment(text), (s) => s.segment);
  return Array.from(text);
}

/** The letters of a running comment, each drawn in a box of its own. */
export function commentLetters(text) {
  return splitGraphemes(text).map((ch) => ({
    ch: /^\s+$/u.test(ch) ? '\u00a0' : ch,
    emoji: /\p{Extended_Pictographic}|\p{Regional_Indicator}/u.test(ch) && !/^[\u00a9\u00ae\u2122]$/u.test(ch),
  }));
}

/** The animation class of a tone's preview in the tone list. */
export function previewEffect(tone, still) {
  return still ? '' : toneEffect(tone);
}

/** A stroke smoothed: a curve through the midpoints of the points, so the first and the last point stay. */
export function smoothPath(points) {
  if (points.length <= 2) return points.slice();
  const out = [points[0]];
  for (let i = 1; i < points.length - 1; i++) {
    const a = points[i], b = points[i + 1];
    out.push({ x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, ctrl: a });
  }
  out.push(points[points.length - 1]);
  return out;
}

/** The width of point i of n: the ends taper to a third of the pen, the middle is the full pen. */
export function taperWidth(i, n, w) {
  if (n <= 1) return w * 0.6;
  const t = Math.min(i, n - 1 - i) / Math.max(1, Math.floor((n - 1) / 2));
  return w * (0.33 + 0.67 * Math.min(1, t));
}

/** Subscribes the overlay's handlers to the bus of call events, each under the guard. Returns what unsubscribes them. */
export function wireOverlay(bus, guard, handlers) {
  return Object.entries(handlers).map(([type, fn]) => bus.on(type, guard.wrap(type, fn)));
}

/** Running comments, at most `max` at once. `show(event, done)` says whether it drew one; done() ends it. */
export function createRunningLimit(show, max = DANMAKU_MAX) {
  let active = 0;
  return {
    push(ev) {
      if (active >= max) return false;
      let ended = false;
      if (!show(ev, () => { if (!ended) { ended = true; active--; } })) return false;
      active++;
      return true;
    },
  };
}

// the calls whose overlay was switched off. Kept here and not in the component: the tile makes the overlay anew on
// every focus. Only the latest are remembered; a call's ID is not used again.
const offCalls = new Set();
const OFF_CALLS_MAX = 32;

/**
 * The guard of the overlay's handlers (STREAM-FX-1): a handler that throws switches the layer off until the call
 * ends. It is not retried, the layer is cleared once, and one line goes to the log. The video is not touched.
 * `callKey` names the call; without it (or with no ID yet) the guard remembers only itself.
 */
export function createOverlayGuard({ log = () => {}, clear = () => {}, callKey = () => '' } = {}) {
  let off = false; // for a guard that has no call's ID
  const enabled = () => {
    const key = callKey();
    return key ? !offCalls.has(key) : !off;
  };
  const switchOff = () => {
    const key = callKey();
    if (!key) { off = true; return; }
    offCalls.add(key);
    if (offCalls.size > OFF_CALLS_MAX) offCalls.delete(offCalls.values().next().value);
  };
  return {
    enabled,
    wrap(name, fn) {
      return (...args) => {
        if (!enabled()) return undefined;
        try {
          return fn(...args);
        } catch (err) {
          switchOff();
          clear();
          log(`overlay ${name} off: ${err && err.message ? err.message : err}`);
          return undefined;
        }
      };
    },
  };
}
