import { writable } from 'svelte/store';
import { ACCENT_KEY, validAccent, accentTokens } from '../accent.js';
import { skin } from './skin.js';
import { isOverlay } from '../look/overlay.js';
import { resolvedTheme } from './theme.js';

/**
 * Own accent: '#rrggbb', or '' for the colour of the theme. Lands on <html> as the inline variable --accent with
 * --accent-ink and --accent-fg, and data-accent="custom" (skins.css works the rest out from --accent). Outlives a change
 * of theme. public/theme-boot.js sets the saved colour and its ink before the first paint. Saved only in localStorage;
 * a value that is not a colour is the colour of the theme.
 */
export function loadAccent() {
  try {
    return validAccent(localStorage.getItem(ACCENT_KEY));
  } catch (_) {
    return '';
  }
}

const store = writable(loadAccent());
export const accent = {
  subscribe: store.subscribe,
  set: (v) => store.set(validAccent(v)),
  update: (fn) => store.update((cur) => validAccent(fn(cur))),
};

// colours of the page now in force (as [r,g,b]), read from a probe element
// "rgb(1, 2, 3)", "rgba(1, 2, 3, 0.5)" and "color(srgb 0.1 0.2 0.3 / 0.5)": the forms a browser reports a colour in
function parse(s) {
  const nums = (String(s).match(/-?[0-9]*[.]?[0-9]+/g) || []).map(Number);
  if (/^rgba?[(]/.test(s) && nums.length >= 3) return [nums[0], nums[1], nums[2], nums.length > 3 ? nums[3] : 1];
  if (/^color[(]srgb /.test(s) && nums.length >= 3) return [nums[0] * 255, nums[1] * 255, nums[2] * 255].map(Math.round).concat(nums.length > 3 ? nums[3] : 1);
  return null;
}
const flat = (c, under) => [0, 1, 2].map((i) => Math.round(c[i] * c[3] + under[i] * (1 - c[3])));
let els;
function domProbe() {
  if (typeof document === 'undefined' || !document.body || !document.createElement) return null;
  if (!els) {
    const mk = (css, cls) => {
      const e = document.createElement('i');
      if (cls) e.className = cls;
      e.setAttribute('aria-hidden', 'true');
      e.style.cssText = `position:fixed;left:-9px;top:-9px;width:1px;height:1px;visibility:hidden;pointer-events:none;transition:none;${css}`;
      document.body.appendChild(e);
      return e;
    };
    // the same four probes twice: on the page, and inside .chat-screen (a theme may repaint it)
    const set = (cls) => ({
      page: mk('background:var(--bg);color:var(--text)', cls),
      panel: mk('background:var(--surface-1)', cls),
      panel2: mk('background:var(--surface-2)', cls),
      panel3: mk('background:var(--surface-3)', cls),
      bubble: mk('background:var(--bubble-out);color:var(--bubble-out-text)', cls),
    });
    els = { page: set(''), chat: set('chat-screen') };
  }
  const read = (e) => {
    const get = (el, prop) => parse(getComputedStyle(el)[prop]);
    const bg = get(e.page, 'backgroundColor');
    const text = get(e.page, 'color');
    if (!bg || !text) return null;
    const base = flat(bg, [0, 0, 0]);
    const lvl = (el) => { const p = get(el, 'backgroundColor'); return p ? flat(p, base) : base; };
    const surface = lvl(e.panel);
    const c = { bg: base, text: flat(text, base), surface, surfaces: [lvl(e.panel2), lvl(e.panel3)] };
    const bub = get(e.bubble, 'backgroundColor');
    const bubText = get(e.bubble, 'color');
    if (bub && bubText) {
      c.bubble = flat(bub, surface);
      c.bubbleText = flat(bubText, c.bubble);
    }
    return c;
  };
  const c = read(els.page);
  if (!c) return null;
  const chat = read(els.chat);
  if (chat) c.chat = chat;
  return c;
}
let probe = domProbe;
/** replaces the reader of the page colours (tests) */
export function setColorProbe(fn) {
  probe = fn;
  apply(get());
}

function get() {
  let v = '';
  store.subscribe((x) => (v = x))();
  return v;
}
const NAMES = ['--accent', '--accent-ink', '--accent-fg', '--bubble-out-text', '--accent-fg-chat', '--bubble-out-text-chat'];
function apply(hex) {
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  for (const n of NAMES) root.style.removeProperty(n);
  if (!hex) {
    delete root.dataset.accent;
    return;
  }
  root.dataset.accent = 'custom';
  root.style.setProperty('--accent', hex); // first, so that the probe sees the page with this accent
  const c = probe() || { bg: [19, 22, 27], text: [233, 237, 242] };
  const t = accentTokens(hex, c);
  for (const n of NAMES) if (t[n]) root.style.setProperty(n, t[n]);
}

store.subscribe((hex) => {
  try {
    if (isOverlay()) { /* a look of a group: not saved */ } else if (hex) localStorage.setItem(ACCENT_KEY, hex);
    else localStorage.removeItem(ACCENT_KEY);
  } catch (_) { /* private mode */ }
  apply(hex);
});

// a change of theme or scheme changes the background the accent text has to read on: worked out again once the page has taken it
const again = () => queueMicrotask(() => apply(get()));
skin.subscribe(again);
resolvedTheme.subscribe(again);
