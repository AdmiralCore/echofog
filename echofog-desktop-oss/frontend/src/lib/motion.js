// The motion of the app (MOTION-1): one place that knows whether things may move, how long they take and
// what the few helpers of the views do. Components use this module or the CSS tokens of app.css, never a
// number of milliseconds of their own.
//
// There is one setting, "Animations": full, moderate or off. The older switch "reduce motion" of the settings
// (stores/feed.js) is the same thing as "off", and the system's own "reduce motion" counts as "off" too:
// whichever asks for less wins.

import { writable, get } from 'svelte/store';
import { reduceMotionPref } from './stores/feed.js';

export { get };

/** The tokens of app.css and what they are when the stylesheet cannot be read (a test, a webview without it). */
export const DUR_FALLBACK = { '--dur-instant': 90, '--dur-fast': 140, '--dur': 200, '--dur-slow': 280, '--dur-hero': 420 };

/** Milliseconds in a CSS time ("200ms", "0.28s"); `fallback` when it is none. */
export function parseMs(text, fallback = 0) {
  const m = /^\s*(-?\d*\.?\d+)\s*(ms|s)\s*$/.exec(String(text));
  if (!m) return fallback;
  return Math.round(Number(m[1]) * (m[2] === 's' ? 1000 : 1));
}

/** A duration token of the stylesheet in milliseconds. */
export function DUR(name = '--dur') {
  const fb = DUR_FALLBACK[name] ?? 200;
  try {
    if (typeof document === 'undefined') return fb;
    return parseMs(getComputedStyle(document.documentElement).getPropertyValue(name), fb);
  } catch (_) {
    return fb;
  }
}

/** A curve (or any value) of the stylesheet, e.g. "--ease-inout"; `fallback` when it cannot be read. */
export function cssToken(name, fallback = 'ease-out') {
  try {
    if (typeof document === 'undefined') return fallback;
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim() || fallback;
  } catch (_) {
    return fallback;
  }
}

// ---- the setting ----------------------------------------------------------------------------------------

const KEY = 'echofog.motion';
const MODES = ['full', 'moderate', 'off'];

function loadMode() {
  try {
    const v = localStorage.getItem(KEY);
    if (MODES.includes(v)) return v;
  } catch (_) { /* private mode */ }
  return get(reduceMotionPref) ? 'off' : 'full';
}

const modeStore = writable(loadMode());
let syncing = false;

/** "full", "moderate" or "off". An unknown value is "full". */
export const animationMode = {
  subscribe: modeStore.subscribe,
  set(v) {
    modeStore.set(MODES.includes(v) ? v : 'full');
  },
  update(fn) {
    this.set(fn(get(modeStore)));
  },
};

modeStore.subscribe((v) => {
  try { localStorage.setItem(KEY, v); } catch (_) { /* private mode */ }
  if (syncing) return;
  syncing = true;
  reduceMotionPref.set(v === 'off'); // the old switch is "off"
  syncing = false;
});
reduceMotionPref.subscribe((on) => {
  if (syncing) return;
  syncing = true;
  if (on) modeStore.set('off');
  else if (get(modeStore) === 'off') modeStore.set('full');
  syncing = false;
});

function systemNow() {
  try {
    return typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
  } catch (_) {
    return false;
  }
}

/** The system's "reduce motion". */
export const systemReduced = writable(systemNow());
try {
  if (typeof matchMedia === 'function') {
    const q = matchMedia('(prefers-reduced-motion: reduce)');
    const on = (e) => systemReduced.set(!!e.matches);
    if (q.addEventListener) q.addEventListener('change', on);
    else if (q.addListener) q.addListener(on);
  }
} catch (_) { /* no media queries */ }

/** What the app does: "full", "moderate" (short shifts and fades, no springs, no wow) or "off". */
export const level = writable('full');
/** true when nothing may move: the system, the user's switch or the mode "off". */
export const reduced = writable(false);
/** true when the "wow" (springs, bursts, confetti) is allowed. */
export const wow = writable(true);

function settle() {
  const off = get(systemReduced) || get(modeStore) === 'off';
  const l = off ? 'off' : get(modeStore) === 'moderate' ? 'moderate' : 'full';
  level.set(l);
  reduced.set(l === 'off');
  wow.set(l === 'full');
}
modeStore.subscribe(settle);
systemReduced.subscribe(settle);

/** Puts data-motion ("full", "moderate", "reduced") on the root element: the stylesheet follows it. Returns a stop function. */
export function installMotion(root = typeof document !== 'undefined' ? document.documentElement : null) {
  if (!root) return () => {};
  const write = (l) => { root.dataset.motion = l === 'off' ? 'reduced' : l; };
  const stop = level.subscribe(write);
  let stopped = false;
  return () => {
    if (stopped) return;
    stopped = true;
    stop();
  };
}

// ---- transitions (svelte/transition shapes) -------------------------------------------------------------------

const none = { duration: 0, delay: 0, css: () => '' };
const ease = (t) => 1 - Math.pow(1 - t, 3); // cubic ease-out, for the css() of a transition

/** Rises by `y` px while appearing. Zero duration when motion is reduced. */
export function fadeUp(node, { y = 8, duration, delay = 0 } = {}) {
  if (get(reduced)) return { ...none, delay: 0 };
  const d = duration ?? DUR('--dur');
  return { delay, duration: d, easing: ease, css: (t, u) => `opacity:${t};transform:translateY(${u * y}px)` };
}

/** Grows from a smaller scale; with `spring` (and the wow allowed) it overshoots a little. */
export function pop(node, { from = 0.85, duration, delay = 0, spring = false } = {}) {
  if (get(reduced)) return { ...none, delay: 0 };
  const d = duration ?? DUR('--dur-fast');
  const over = spring && get(wow);
  const easing = over ? (t) => { const c = 1.70158; const x = t - 1; return 1 + (c + 1) * x * x * x + c * x * x; } : ease;
  return { delay, duration: d, easing, css: (t) => `opacity:${Math.min(1, t * 1.4)};transform:scale(${from + (1 - from) * t})` };
}

/** Slides in from the side by `x` px. */
export function slideX(node, { x = 24, duration, delay = 0 } = {}) {
  if (get(reduced)) return { ...none, delay: 0 };
  const d = duration ?? DUR('--dur-slow');
  return { delay, duration: d, easing: ease, css: (t, u) => `opacity:${t};transform:translateX(${u * x}px)` };
}

/**
 * The animation of a keyed list (animate:flipList): a row slides from where it was to where it is. Only a row
 * that is in view before or after the move moves (a long list does not animate what nobody sees); a row that
 * did not move, and reduced motion, give a duration of zero. Only transform is animated.
 */
export function flipList(node, { from, to }, { within, duration } = {}) {
  const dx = from.left - to.left;
  const dy = from.top - to.top;
  if (get(reduced) || (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5)) return { ...none };
  if (within && typeof within.getBoundingClientRect === 'function') {
    const v = within.getBoundingClientRect();
    const seen = (r) => r.bottom > v.top && r.top < v.bottom && r.right > v.left && r.left < v.right;
    if (!seen(from) && !seen(to)) return { ...none };
  }
  const d = duration ?? DUR('--dur');
  return { delay: 0, duration: d, easing: ease, css: (t, u) => `transform:translate(${u * dx}px, ${u * dy}px)` };
}

// ---- the chat: what moves, and when -------------------------------------------------------------------------

/** How many new messages at once still animate: more is a batch (a reconnect, a page) and stays still. */
export const ENTER_MAX = 5;
/** The pause between messages that came in a row (ms). */
export const ENTER_STEP = 30;

/** How my own new message comes out of the field: null when nothing moves. */
export function sendPlan() {
  const l = get(level);
  if (l === 'off') return null;
  if (l === 'moderate') return { kind: 'fade', spring: false };
  return { kind: 'hero', spring: true };
}

/**
 * Which of the messages in the feed move as they appear. `known` is the set of ids the feed showed before
 * (null: this chat has just been opened, nothing was shown); `prepending`: an older page was put in front;
 * `visible`: someone looks at the window. Only messages at the end that are new and few, and only where motion
 * is allowed, get a plan: { kind: 'send' | 'fade' | 'in', delay }. History, the first open, a batch after a
 * reconnect and a hidden window never move.
 */
export function enterPlan({ known, msgs, prepending = false, visible = true }) {
  const out = new Map();
  if (!known || prepending || !visible || get(reduced)) return out;
  const fresh = msgs.filter((m) => !known.has(m.id));
  if (!fresh.length || fresh.length > ENTER_MAX) return out;
  const moderate = get(level) === 'moderate';
  let theirs = 0;
  for (const m of fresh) {
    if (m.mine) {
      const p = sendPlan();
      if (p) out.set(m.id, { kind: p.kind === 'hero' ? 'send' : 'fade', delay: 0 });
    } else {
      out.set(m.id, { kind: 'in', delay: moderate ? 0 : theirs * ENTER_STEP });
      theirs++;
    }
  }
  return out;
}

/** The count on the button "down": new messages of others that arrived while the end is out of view. */
export function unseenBelow({ atBottom, added, current }) {
  if (atBottom) return 0;
  return current + added.filter((m) => !m.mine).length;
}

// ---- a message deleted: its neighbours close up -------------------------------------------------------------

/** How many rows may move at once (the rule: about twenty animated elements). */
export const FLIP_MAX = 20;

/** The ids of messages that were not deleted in `prev` (id -> deleted) and are now. */
export function deletedNow(prev, msgs) {
  const out = [];
  for (const m of msgs) if (m.deleted && prev.has(m.id) && prev.get(m.id) === false) out.push(m.id);
  return out;
}

/**
 * The rows that slide when the layout changed under them: `before` and `after` map an id to its box; `view` is the
 * box of the window. Only rows that moved and are in view before or after, at most FLIP_MAX, nearest to the middle
 * of the window first. Nothing when motion is reduced. Returns [{ id, dx, dy }]: the move from where it was.
 */
export function planFlip(before, after, view, max = FLIP_MAX) {
  if (get(reduced)) return [];
  const seen = (r) => r && r.bottom > view.top && r.top < view.bottom;
  const mid = (view.top + view.bottom) / 2;
  const rows = [];
  for (const [id, a] of after) {
    const b = before.get(id);
    if (!b) continue;
    const dx = b.left - a.left;
    const dy = b.top - a.top;
    if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5) continue;
    if (!seen(a) && !seen(b)) continue;
    rows.push({ id, dx, dy, d: Math.abs((a.top + a.bottom) / 2 - mid) });
  }
  rows.sort((x, y) => x.d - y.d);
  return rows.slice(0, max).map(({ id, dx, dy }) => ({ id, dx, dy }));
}
