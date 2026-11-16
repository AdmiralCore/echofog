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
export function flipList(node, { from, to }, { within, duration, easing } = {}) {
  const dx = from.left - to.left;
  const dy = from.top - to.top;
  if (get(reduced) || (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5)) return { ...none };
  if (within && typeof within.getBoundingClientRect === 'function') {
    const v = within.getBoundingClientRect();
    const seen = (r) => r.bottom > v.top && r.top < v.bottom && r.right > v.left && r.left < v.right;
    if (!seen(from) && !seen(to)) return { ...none };
  }
  const d = duration ?? DUR('--dur');
  return { delay: 0, duration: d, easing: easing ?? ease, css: (t, u) => `transform:translate(${u * dx}px, ${u * dy}px)` };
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

// ---- MOTION-1b: navigation and lists --------------------------------------------------------------------------
//
// Panels slide, windows grow out of the place that asked for them, lists move their rows, an indicator slides
// to its new place. Every rule here is a pure function of the setting, so it can be tested without a browser.

/** The pause between the items of a menu (ms) and how many steps the ladder has at most. */
export const MENU_STEP = 15;
export const MENU_MAX = 8;
/** The pause between the parts of a screen that come in a staircase (ms) and the longest staircase. */
export const STAIR_STEP = 60;
export const STAIR_MAX = 6;
/** How far a changed chat shifts (px). */
export const SWITCH_SHIFT = 6;
/** How long the old view is held while the new one is not ready (ms); later a skeleton shows. */
export const HOLD_MAX = 150;
/** A panel closes in this share of the time it opened in. */
export const CLOSE_SHARE = 0.7;

/** A window or a popover grows from `origin` (a CSS transform-origin) by 0.96 -> 1 with a fade; moderate: only the fade. */
export function popOrigin(node, { origin, anchor, duration, delay = 0 } = {}) {
  if (get(reduced)) return { ...none };
  const from = get(level) === 'moderate' ? 1 : 0.96;
  const d = duration ?? DUR('--dur');
  let o = origin;
  if (!o) {
    try { o = originOf(anchor, node.getBoundingClientRect()); } catch (_) { o = '50% 50%'; }
  }
  return { delay, duration: d, easing: ease, css: (t) => `opacity:${t};transform:scale(${from + (1 - from) * t});transform-origin:${o}` };
}

/** The box of what has the focus now (the button that opened a window), or null: where a window grows from. */
export function anchorNow() {
  try {
    const el = typeof document !== 'undefined' ? document.activeElement : null;
    if (!el || el === document.body || !el.getBoundingClientRect) return null;
    const r = el.getBoundingClientRect();
    return r.width && r.height ? { left: r.left, top: r.top, width: r.width, height: r.height } : null;
  } catch (_) {
    return null;
  }
}

/** A fade of the backdrop of a window: opacity only, the fast time. */
export function veil(node, { duration, delay = 0 } = {}) {
  if (get(reduced)) return { ...none };
  return { delay, duration: duration ?? DUR('--dur-fast'), easing: ease, css: (t) => `opacity:${t}` };
}

/** The origin of a window or a menu in its own box: the centre of the anchor, as "Xpx Ypx" ("50% 50%" without one). */
export function originOf(anchor, box) {
  if (!anchor || !box) return '50% 50%';
  const x = Math.round(anchor.left + anchor.width / 2 - box.left);
  const y = Math.round(anchor.top + anchor.height / 2 - box.top);
  return `${x}px ${y}px`;
}

/** A side panel comes in from the side in the slow time. */
export function slideXOpen(node, { x = 24, duration, delay = 0 } = {}) {
  if (get(reduced)) return { ...none };
  const d = duration ?? DUR('--dur-slow');
  return { delay, duration: d, easing: ease, css: (t, u) => `opacity:${t};transform:translateX(${u * x}px)` };
}

/** It goes out faster than it came in, and what is under it takes clicks at once. */
export function slideXClose(node, { x = 24, duration, delay = 0 } = {}) {
  if (get(reduced)) return { ...none };
  const d = duration ?? Math.round(DUR('--dur-slow') * CLOSE_SHARE);
  return { delay, duration: d, easing: ease, css: (t, u) => `opacity:${t};transform:translateX(${u * x}px);pointer-events:none` };
}

/** The parts of a screen in a staircase: part `index` rises a little later than the one before it. */
export function stairs(node, { index = 0, y = 10, step = STAIR_STEP, max = STAIR_MAX, duration } = {}) {
  if (get(reduced)) return { ...none };
  const d = duration ?? DUR('--dur-slow');
  const wait = get(level) === 'moderate' ? 0 : Math.min(Math.max(0, index), max) * step;
  return { delay: wait, duration: d, easing: ease, css: (t, u) => `opacity:${t};transform:translateY(${u * y}px)` };
}

/** A toast goes out to the right (a swipe or a click on it). */
export function toastOut(node, { x = 48, duration, delay = 0 } = {}) {
  if (get(reduced)) return { ...none };
  const d = duration ?? DUR('--dur-fast');
  return { delay, duration: d, easing: ease, css: (t, u) => `opacity:${t};transform:translateX(${u * x}px)` };
}

/** The pause before menu item `i` appears (ms): a ladder of MENU_STEP, MENU_MAX steps at most, only where the wow is allowed. */
export function menuDelay(i) {
  if (!get(wow)) return 0;
  return Math.min(Math.max(0, i | 0), MENU_MAX) * MENU_STEP;
}

/**
 * What the badge of unread does when its number goes from `prev` to `next`: 'pop' (it appears), 'bump' (the number
 * grew), 'shrink' (read: it gets small and goes), 'fade' (the moderate mode: only opacity), or null.
 */
export function badgePlan(prev, next) {
  if (get(reduced)) return null;
  const p = Number(prev) || 0;
  const n = Number(next) || 0;
  if (p === n) return null;
  const moderate = get(level) === 'moderate';
  if (p === 0 && n > 0) return moderate ? 'fade' : 'pop';
  if (n === 0 && p > 0) return moderate ? 'fade' : 'shrink';
  if (n > p) return moderate ? null : 'bump';
  return null;
}

/** The shift of a chat that was changed: `from` and `to` are the places in the list (-1 or null: nothing was open). */
export function switchPlan(from, to) {
  if (get(reduced)) return null;
  if (to === null || to === undefined || to < 0 || from === to) return null;
  const fade = DUR('--dur-fast');
  if (from === null || from === undefined || from < 0) return { dy: 0, fade };
  return { dy: to > from ? SWITCH_SHIFT : -SWITCH_SHIFT, fade };
}

/** The old view stays for HOLD_MAX ms; after that the skeleton shows. `waited` is how long the new one has been late. */
export function holdPlan(waited) {
  return waited <= HOLD_MAX ? 'hold' : 'skeleton';
}

/**
 * The indicator of a tab or of the rail from the box it was in (`from`) to the box it is in (`to`): the FLIP
 * of a transform, { dx, dy, sx, sy }. null when it did not move, when there was none before, or when nothing may move.
 */
export function sliderPlan(from, to) {
  if (get(reduced) || !from || !to) return null;
  const dx = from.left - to.left;
  const dy = from.top - to.top;
  const sx = to.width ? from.width / to.width : 1;
  const sy = to.height ? from.height / to.height : 1;
  if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5 && Math.abs(sx - 1) < 0.01 && Math.abs(sy - 1) < 0.01) return null;
  return { dx, dy, sx, sy };
}

/** A swipe of a toast to the right: far enough (80 px) or a fast flick (at least 24 px at 0.5 px/ms). dt in ms. */
export function swipeOut(dx, dt) {
  if (!(dx > 0)) return false;
  if (dx >= 80) return true;
  return dx >= 24 && dt > 0 && dx / dt >= 0.5;
}

/** The shake of a field that was filled in wrong: two swings of 3 px. null where nothing may move. */
export function shakePlan() {
  if (get(reduced)) return null;
  return { swings: 2, px: 3, duration: DUR('--dur-slow') };
}

/** The shimmer of a skeleton runs where motion is allowed. */
export function shimmer() {
  return !get(reduced);
}

/**
 * A sliding indicator (an action on the container). The container holds the active item matched by `active`; the
 * action puts one element in it (class "slide-ind" and `cls`) and moves it to the active item: at once the first time,
 * later by a FLIP (WAAPI, transform only). `fit(el, box)` may return another box than the item's own. `key` is anything
 * that changes with the choice: the action runs again when it does.
 */
export function slideIndicator(node, params) {
  let { active, cls = '', key, fit } = params;
  const ind = typeof document !== 'undefined' ? document.createElement('span') : null;
  if (!ind) return {};
  ind.className = ('slide-ind ' + cls).trim();
  ind.setAttribute('aria-hidden', 'true');
  node.insertBefore(ind, node.firstChild);
  let prev = null;
  let stopped = false;

  function boxOf() {
    const el = node.querySelector(active);
    if (!el) return null;
    const r = el.getBoundingClientRect();
    const n = node.getBoundingClientRect();
    const own = { left: r.left - n.left + node.scrollLeft, top: r.top - n.top + node.scrollTop, width: r.width, height: r.height };
    return fit ? fit(el, own) : own;
  }
  function place(animate) {
    if (stopped) return;
    const b = boxOf();
    if (!b || !b.width) { ind.style.opacity = '0'; prev = null; return; }
    ind.style.opacity = '';
    ind.style.left = b.left + 'px';
    ind.style.top = b.top + 'px';
    ind.style.width = b.width + 'px';
    ind.style.height = b.height + 'px';
    if (animate && prev && typeof ind.animate === 'function') {
      const p = sliderPlan(prev, b);
      if (p) {
        const from = `translate(${p.dx}px, ${p.dy}px) scale(${p.sx}, ${p.sy})`;
        ind.animate([{ transform: from, transformOrigin: '0 0' }, { transform: 'none', transformOrigin: '0 0' }],
          { duration: DUR('--dur-slow'), easing: cssToken('--ease-inout', 'ease-in-out') });
      }
    }
    prev = b;
  }
  place(false);
  let ro = null;
  try {
    if (typeof ResizeObserver === 'function') { ro = new ResizeObserver(() => place(false)); ro.observe(node); }
  } catch (_) { /* no observer: the indicator moves on the next choice */ }
  return {
    update(p) {
      ({ active, cls = '', key, fit } = p);
      Promise.resolve().then(() => place(true));
    },
    destroy() {
      stopped = true;
      if (ro) ro.disconnect();
      ind.remove();
    },
  };
}

/** The cubic in-out for what moves from one place to another (the rows of a list). */
export const easeInOut = (t) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);

/** A row of a list moves to its new place: the in-out curve of a move. `on` false (the first drawing): it does not. */
export function rowMove(node, pos, { on = true } = {}) {
  if (!on) return { ...none };
  return flipList(node, pos, { easing: easeInOut });
}

/** A row that is new in a list rises in; `on` false (the list is being drawn for the first time): it does not. */
export function rowIn(node, { on = true, y = 6 } = {}) {
  if (!on) return { ...none };
  return fadeUp(node, { y });
}

/** The badge of unread appears: it pops with a spring (the moderate mode: only a fade). */
export function badgeIn(node, { on = true } = {}) {
  const p = on ? badgePlan(0, 1) : null;
  if (!p) return { ...none };
  if (p === 'fade') return veil(node);
  return pop(node, { from: 0.4, spring: true, duration: DUR('--dur') });
}

/** It was read: the badge gets small and goes (the moderate mode: a fade). */
export function badgeOut(node, { on = true } = {}) {
  const p = on ? badgePlan(1, 0) : null;
  if (!p) return { ...none };
  if (p === 'fade') return veil(node);
  return { delay: 0, duration: DUR('--dur-fast'), easing: ease, css: (t) => `opacity:${t};transform:scale(${0.4 + 0.6 * t})` };
}

/** An action on a badge that shows a count: when the number grows it jumps once (the full mode only). */
export function bump(node, count) {
  let prev = count;
  return {
    update(next) {
      const p = badgePlan(prev, next);
      prev = next;
      if (p === 'bump' && typeof node.animate === 'function') {
        node.animate([{ transform: 'scale(1)' }, { transform: 'scale(1.25)', offset: 0.4 }, { transform: 'scale(1)' }],
          { duration: DUR('--dur'), easing: cssToken('--ease-out', 'ease-out') });
      }
    },
  };
}

/**
 * An action on the screen of a chat: when another chat is opened, the screen fades in and shifts by 6 px in the
 * direction of the list. `order` is the ids of the list in their places; nothing moves for the first chat or where
 * motion is off.
 */
export function chatSwitch(node, { id, order = [] }) {
  let cur = id;
  let ord = order;
  return {
    update(n) {
      if (n.id === cur) { ord = n.order; return; }
      const plan = switchPlan(ord.indexOf(cur), n.order.indexOf(n.id));
      cur = n.id;
      ord = n.order;
      if (!plan || typeof node.animate !== 'function') return;
      node.animate([{ opacity: 0.4, transform: `translateY(${plan.dy}px)` }, { opacity: 1, transform: 'none' }],
        { duration: plan.fade, easing: cssToken('--ease-out', 'ease-out') });
    },
  };
}

/** An action: whenever `error` becomes a new text, the element shakes (two swings of 3 px). Not where nothing may move. */
export function shakeOn(node, error) {
  let last = error || '';
  return {
    update(next) {
      const e = next || '';
      const fresh = e && e !== last;
      last = e;
      const p = fresh ? shakePlan() : null;
      if (!p || typeof node.animate !== 'function') return;
      const a = [{ transform: 'none' }];
      for (let i = 0; i < p.swings; i++) a.push({ transform: `translateX(${-p.px}px)` }, { transform: `translateX(${p.px}px)` });
      a.push({ transform: 'none' });
      node.animate(a, { duration: p.duration, easing: cssToken('--ease-inout', 'ease-in-out') });
    },
  };
}

/** A transition that does nothing and takes no time (a panel that is a window of its own). */
export const still = () => ({ ...none });

// ---- MOTION-1c: calls and streams ------------------------------------------------------------------------------
//
// The budget: a stream of 1080p60 must not lose frames to the interface. Only transform and opacity move, few things
// move at once, and the ring of a speaker follows the voice smoothly without flashing more than three times a second.

/** The time constant of the smoothing of a voice level (ms). */
export const SMOOTH_MS = 60;
/** The shortest time the ring of a speaker stays in one state (ms): three full flashes take at least a second. */
export const RING_HOLD = 340;

/** A tile comes in (a person joins, a stream starts) from `anchor` (the box of the button that asked) or from its middle. */
export function tileIn(node, { on = true, anchor, duration, delay = 0 } = {}) {
  if (!on || get(reduced)) return { ...none };
  const from = get(level) === 'moderate' ? 1 : 0.9;
  let o = '50% 50%';
  if (anchor) {
    try { o = originOf(anchor, node.getBoundingClientRect()); } catch (_) { o = '50% 50%'; }
  }
  return { delay, duration: duration ?? DUR('--dur'), easing: ease, css: (t) => `opacity:${t};transform:scale(${from + (1 - from) * t});transform-origin:${o}` };
}

/** A tile goes out: it shrinks and fades, faster than it came. */
export function tileOut(node, { on = true, duration } = {}) {
  if (!on || get(reduced)) return { ...none };
  const from = get(level) === 'moderate' ? 1 : 0.9;
  return { delay: 0, duration: duration ?? Math.round(DUR('--dur') * CLOSE_SHARE), easing: ease, css: (t) => `opacity:${t};transform:scale(${from + (1 - from) * t})` };
}

/** One step of an exponential smoothing of a voice level (0..1) over `dt` ms. */
export function smoothLevel(prev, next, dt) {
  const n = Math.min(1, Math.max(0, Number(next) || 0));
  if (prev === undefined || prev === null || Number.isNaN(prev)) return n;
  const k = 1 - Math.exp(-Math.max(0, dt) / SMOOTH_MS);
  return Math.min(1, Math.max(0, prev + (n - prev) * k));
}

/** The ring of a speaker at a level: thickness in whole px (2..4) and brightness (0.55..1). Never less as the voice grows. */
export function ringOf(levelNow) {
  const l = Math.min(1, Math.max(0, Number(levelNow) || 0));
  return { px: 2 + Math.floor(l * 2.999), alpha: Math.round((0.55 + 0.45 * l) * 100) / 100 };
}

/**
 * The state of the ring (on or off) from what the voice says now. It switches at once the first time and then holds
 * each state for RING_HOLD ms, so it cannot flash more than three times a second. `state` is { on, at } (at: ms of the
 * last change); the result is the new state.
 */
export function gateRing(state, want, now) {
  if (!!want === !!state.on) return state;
  if (now - state.at < RING_HOLD) return state;
  return { on: !!want, at: now };
}
