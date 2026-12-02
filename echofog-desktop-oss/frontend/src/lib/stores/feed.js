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
    return v === 'bubbles' || v === 'cards' || v === 'compact' ? v : 'auto';
  } catch (_) {
    return 'auto';
  }
}

export const feedPref = writable(load());
feedPref.subscribe((v) => {
  try { localStorage.setItem(KEY, v); } catch (_) { /* private mode */ }
});

export function feedMode(pref, members = 0) {
  if (pref === 'bubbles' || pref === 'cards' || pref === 'compact') return pref;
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
// Five different people with the same reaction on one message, all within a minute, burst over the
// chat. The count is a pure function of the reactions the log already holds: each reaction carries
// the author and the author's clock time (ms). No server, no metadata, no local clock.

export const COMBO_N = 5;
export const COMBO_WINDOW_MS = 60_000;

// The people of one emoji with the time of the reaction that stands, one row per person (the log
// keeps one register per author; a repeated row is resolved the same way: the latest one wins).
function holdersOf(r) {
  const by = Array.isArray(r && r.by) ? r.by : [];
  const at = Array.isArray(r && r.at) ? r.at : [];
  const latest = new Map();
  for (let i = 0; i < by.length; i++) {
    const who = by[i];
    const when = at[i];
    if (typeof who !== 'string' || !who || !Number.isFinite(when)) continue;
    const seen = latest.get(who);
    if (seen === undefined || when > seen) latest.set(who, when);
  }
  return [...latest].map(([who, when]) => ({ who, at: when }));
}

const byTimeAndId = (a, b) => a.at - b.at || (a.who < b.who ? -1 : a.who > b.who ? 1 : 0);

// Code-point order, so two implementations agree on a tie without depending on UTF-16 units.
function byCodePoint(a, b) {
  const x = [...a];
  const y = [...b];
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    const d = x[i].codePointAt(0) - y[i].codePointAt(0);
    if (d) return d;
  }
  return x.length - y.length;
}

/** The one burst of a message, or null. Key: the message id and the winning emoji. */
export function comboOf(m) {
  if (!m || m.deleted || typeof m.id !== 'string' || !m.id || !Array.isArray(m.reactions)) return null;
  let best = null;
  for (const r of m.reactions) {
    if (!r || typeof r.emoji !== 'string' || !r.emoji) continue;
    const people = holdersOf(r).sort(byTimeAndId);
    for (let i = 0; i + COMBO_N <= people.length; i++) {
      const fifth = people[i + COMBO_N - 1];
      if (fifth.at - people[i].at > COMBO_WINDOW_MS) continue;
      if (!best || fifth.at < best.at || (fifth.at === best.at && byCodePoint(r.emoji, best.emoji) < 0)) {
        best = { emoji: r.emoji, at: fifth.at, by: people.slice(i, i + COMBO_N).map((p) => p.who) };
      }
      break;
    }
  }
  if (!best) return null;
  return { key: m.id + '/' + best.emoji, id: m.id, emoji: best.emoji, by: best.by };
}

/** Every burst of a list of messages, sorted by key so two reads compare equal in any order. */
export function comboBursts(messages) {
  const out = [];
  for (const m of messages || []) {
    const b = comboOf(m);
    if (b) out.push(b);
  }
  return out.sort((a, b) => (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
}

// A burst plays only when it forms in front of the reader: what the loaded history already holds
// when a bubble appears is the past. It does not play, and it is not written to the shown set
// either, so opening a long chat neither storms nor marks unseen bursts as shown.

/** The burst key a message already carried when its bubble appeared, or null. */
export function pastBurstKey(m) {
  const b = comboOf(m);
  return b ? b.key : null;
}

/** The burst that has just formed in front of the reader, or null. */
export function liveBurst(m, pastKey) {
  const b = comboOf(m);
  return b && b.key !== pastKey ? b : null;
}

// The keys this device has already shown. A view preference only: it is never sent and never signed.
const COMBO_SEEN_KEY = 'echofog.comboSeen';
const COMBO_SEEN_MAX = 500;

export function loadBurstSeen() {
  try {
    const v = JSON.parse(localStorage.getItem(COMBO_SEEN_KEY) || '[]');
    const keys = (Array.isArray(v) ? v.filter((k) => typeof k === 'string') : []).slice(-COMBO_SEEN_MAX);
    return new Set(keys);
  } catch (_) {
    return new Set();
  }
}

export const burstSeen = loadBurstSeen();

/** Remembers a burst key; false when it was already shown (a re-read never repeats it). */
export function markBurstSeen(key, seen = burstSeen) {
  if (!key || seen.has(key)) return false;
  seen.add(key);
  while (seen.size > COMBO_SEEN_MAX) seen.delete(seen.values().next().value);
  try { localStorage.setItem(COMBO_SEEN_KEY, JSON.stringify([...seen])); } catch (_) { /* private mode */ }
  return true;
}

// ---- reaction frequency (docs/protocol/v2/combos.md §5) ---------------------------------------
// One person's reaction changes are held to one per 400 ms and fifteen a minute, so spam cannot
// make the whole chat flicker. The clock is passed in, so the rule is testable without waiting.

export const REACT_MIN_GAP_MS = 400;
export const REACT_PER_MINUTE = 15;
// A system clock may step back a little; marks up to this far ahead are still the same window.
export const CLOCK_SKEW_MS = 2_000;

export function makeReactionLimiter({ gapMs = REACT_MIN_GAP_MS, perMinute = REACT_PER_MINUTE, skewMs = CLOCK_SKEW_MS } = {}) {
  let times = [];
  return function allow(now) {
    if (!Number.isFinite(now)) return false;
    // A mark a little ahead of now is a clock that stepped back, not a reason to forget the
    // window; a mark far ahead is junk and is dropped.
    times = times.filter((t) => t <= now + skewMs && now - t < 60_000);
    if (times.length >= perMinute) return false;
    // The gap is measured from the latest mark, so a step back neither opens the gate nor
    // wipes the minute.
    if (times.length && now - Math.max(...times) < gapMs) return false;
    times.push(now);
    return true;
  };
}

export const reactionGate = makeReactionLimiter();
