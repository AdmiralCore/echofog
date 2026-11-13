import { writable, get } from 'svelte/store';
import { parseDoodle, MAX_LAYERS } from '../doodles.js';

/**
 * How a conversation is drawn. "bubbles" (Telegram-like, own messages on the right) suits direct
 * and small chats; "compact" (no bubbles, one dense row per message) keeps big groups readable.
 * The user's choice is 'auto' (default), 'bubbles' or 'compact'; auto picks compact for a channel
 * with more than COMPACT_ABOVE members. Screens call feedMode(pref, memberCount) and put the
 * result on the feed as data-feed="…" (app.css and the gallery show both looks).
 */
const KEY = 'echofog.feed';
export const COMPACT_ABOVE = 50;

function load() {
  try {
    const v = localStorage.getItem(KEY);
    return v === 'bubbles' || v === 'compact' ? v : 'auto';
  } catch (_) {
    return 'auto';
  }
}

export const feedPref = writable(load());
feedPref.subscribe((v) => {
  try { localStorage.setItem(KEY, v); } catch (_) { /* private mode */ }
});

export function feedMode(pref, members = 0) {
  if (pref === 'bubbles' || pref === 'compact') return pref;
  return members > COMPACT_ABOVE ? 'compact' : 'bubbles';
}

// ---- doodles (docs/protocol/v2/doodles.md) ----------------------------------------------------
// A drawing is a chain of messages: the original (layer 0) and edits (layers 1..7) that name it by
// id. feed.js owns the order and the playback clock; the canvas component only paints frames.

const PAUSE = 300; // ms between layers, spec §8

function doodleOf(m) {
  return parseDoodle(m && (m.meta || m.metadata || ''));
}

function layerOf(m, d) {
  return d.layer === 0 ? m.id : d.base;
}

/** The layers of the drawing whose original is rootId, in the total order of spec §5. */
export function doodleLayers(messages, rootId) {
  const out = [];
  for (const m of messages || []) {
    const d = doodleOf(m);
    if (!d || layerOf(m, d) !== rootId) continue;
    out.push({ id: m.id, layer: d.layer, doodle: d, mine: !!m.mine, author: m.sender || '' });
  }
  out.sort((a, b) => a.layer - b.layer || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  return out;
}

function durationOf(d) {
  let max = 0;
  for (const s of d.strokes || []) {
    for (const p of s.points || []) if (p.t > max) max = p.t;
  }
  return max;
}

/** Adds the playback offsets of spec §8 to the layers. */
export function doodleTimeline(layers) {
  let at = 0;
  const frames = [];
  for (const l of layers || []) {
    const duration = durationOf(l.doodle);
    frames.push({ ...l, offset: at, duration });
    at += duration + PAUSE;
  }
  return { frames, total: frames.length ? at - PAUSE : 0 };
}

/** What is visible at ms: for each frame, how many points of each stroke have come. */
export function doodleFrame(layers, ms) {
  return doodleTimeline(layers).frames.map((f) => {
    const local = ms - f.offset;
    return {
      id: f.id,
      layer: f.layer,
      offset: f.offset,
      strokes: (f.doodle.strokes || []).map((s) => {
        let visible = 0;
        if (s.t <= local) {
          for (const p of s.points) {
            if (p.t > local) break;
            visible++;
          }
        }
        return { stroke: s, visible };
      }),
    };
  });
}

/** The number of the next layer, or 0 when the chain is full. */
export function doodleNextLayer(layers) {
  let max = -1;
  for (const l of layers || []) if (l.layer > max) max = l.layer;
  const next = max + 1;
  return next > 0 && next < MAX_LAYERS ? next : 0;
}

/** True when the system or the user asks for less motion; the static look still applies. */
export function motionReduced(systemReduced = reducedMotionPreferred(), userReduced = get(reduceMotionPref)) {
  return !!(systemReduced || userReduced);
}

/** Auto-play is off when the system or the user asks for less motion; a press still plays. */
export function autoPlayAllowed(systemReduced = reducedMotionPreferred(), userReduced = get(reduceMotionPref)) {
  return !motionReduced(systemReduced, userReduced);
}

/** The system's "reduce motion" preference, false where there is no matchMedia. */
export function reducedMotionPreferred() {
  try {
    return typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
  } catch (_) {
    return false;
  }
}

// The user's own "reduce motion" switch in the settings, independent of the system one. It is a
// view preference (localStorage), so it costs nothing on the network and survives a restart.
const MOTION_KEY = 'echofog.reduceMotion';

function loadReduceMotion() {
  try {
    return localStorage.getItem(MOTION_KEY) === '1';
  } catch (_) {
    return false;
  }
}

export const reduceMotionPref = writable(loadReduceMotion());
reduceMotionPref.subscribe((v) => {
  try { localStorage.setItem(MOTION_KEY, v ? '1' : '0'); } catch (_) { /* private mode */ }
});

// ---- combos (docs/protocol/v2/combos.md) ------------------------------------------------------
// The signatures the view and the tests are written against. The count, the shown set and the
// frequency limit come next; until then nothing bursts.

export const COMBO_N = 0;
export const COMBO_WINDOW_MS = 0;

export function comboOf() {
  return null;
}

export function comboBursts() {
  return [];
}

/** The keys this device has already shown; a view preference only, never sent and never signed. */
export function loadBurstSeen() {
  return new Set();
}

export const burstSeen = loadBurstSeen();

/** Remembers a burst key; false when it was already shown (a re-read never repeats it). */
export function markBurstSeen() {
  return false;
}

export const REACT_MIN_GAP_MS = 0;
export const REACT_PER_MINUTE = 0;

export function makeReactionLimiter() {
  return () => false;
}

export const reactionGate = makeReactionLimiter();
