import { writable } from 'svelte/store';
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

/** The layers of the drawing whose original is rootId, in the total order of spec §5. */
export function doodleLayers(messages, rootId) {
  return [];
}

/** Adds the playback offsets of spec §8 to the layers. */
export function doodleTimeline(layers) {
  return { frames: [], total: 0 };
}

/** What is visible at ms: for each frame, the part of each stroke whose points have come. */
export function doodleFrame(layers, ms) {
  return [];
}

/** The number of the next layer, or 0 when the chain is full. */
export function doodleNextLayer(layers) {
  return 0;
}

/** Auto-play is off when the system asks for reduced motion; a manual press still plays. */
export function autoPlayAllowed(reduced) {
  return true;
}

/** The system's "reduce motion" preference, false where there is no matchMedia. */
export function reducedMotionPreferred() {
  return false;
}
