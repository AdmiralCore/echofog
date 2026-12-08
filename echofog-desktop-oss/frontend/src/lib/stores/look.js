import { writable, get } from 'svelte/store';
import { isOverlay } from '../look/overlay.js';

/**
 * The look of messages: where own ones stand, the gap, what is shown, the shape, the font, the size, own colours and the
 * density of the bubbles. One object in localStorage, every field checked on read; the default look puts nothing on the page.
 * The choice reaches the page as attributes and variables on <html> (lookView), the rules are in features/chat/chat.css.
 */
export const LOOK_KEY = 'echofog.look';

export const LOOK_DEFAULT = {
  side: 'right', gap: 0, avatars: true, names: true, time: true,
  shape: 'theme', radius: 14, font: 'theme', size: 0, inCol: '', outCol: '', op: 100,
};

export const FONTS = {
  theme: '',
  inter: '"Inter","Segoe UI",sans-serif',
  segoe: '"Segoe UI",system-ui,sans-serif',
  georgia: 'Georgia,"Times New Roman",serif',
  palatino: '"Palatino Linotype","Book Antiqua",Palatino,serif',
  mono: '"Cascadia Code",Consolas,"Courier New",monospace',
  narrow: '"Bahnschrift","Arial Narrow",sans-serif',
  hand: '"Segoe Print","Segoe Script","Comic Sans MS",cursive',
  comic: '"Comic Sans MS","Comic Sans",cursive',
};

const SHAPES = ['theme', 'round', 'drop', 'cut'];
const int = (v, lo, hi) => Number.isInteger(v) && v >= lo && v <= hi;
const hexOf = (v) => (typeof v === 'string' && /^#[0-9a-f]{6}$/i.test(v) ? v.toLowerCase() : '');

/** A look read from anywhere: each field that is wrong is the default of that field. */
export function validLook(v) {
  const d = LOOK_DEFAULT;
  const o = v && typeof v === 'object' && !Array.isArray(v) ? v : {};
  return {
    side: o.side === 'left' ? 'left' : 'right',
    gap: int(o.gap, 0, 24) ? o.gap : d.gap,
    avatars: typeof o.avatars === 'boolean' ? o.avatars : d.avatars,
    names: typeof o.names === 'boolean' ? o.names : d.names,
    time: typeof o.time === 'boolean' ? o.time : d.time,
    shape: SHAPES.includes(o.shape) ? o.shape : d.shape,
    radius: int(o.radius, 0, 26) ? o.radius : d.radius,
    font: typeof o.font === 'string' && Object.prototype.hasOwnProperty.call(FONTS, o.font) ? o.font : d.font,
    size: o.size === 0 || int(o.size, 12, 22) ? o.size : d.size,
    inCol: hexOf(o.inCol),
    outCol: hexOf(o.outCol),
    op: int(o.op, 15, 100) ? o.op : d.op,
  };
}

function lum(hex) {
  const c = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((x) => (x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4));
  return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
}

/** The text on a colour of one's own: black or white, whichever reads better (4.5 to 1 at the least). */
export function readableInk(hex) {
  const l = lum(hex);
  return 1.05 / (l + 0.05) >= (l + 0.05) / 0.05 ? '#fff' : '#000';
}

const rgbOf = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
const hexOfRgb = (c) => '#' + c.map((x) => Math.max(0, Math.min(255, Math.round(x))).toString(16).padStart(2, '0')).join('');
const lumRgb = (c) => {
  const f = c.map((x) => x / 255).map((x) => (x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4));
  return 0.2126 * f[0] + 0.7152 * f[1] + 0.0722 * f[2];
};
const ratioRgb = (a, b) => { const [x, y] = [lumRgb(a), lumRgb(b)].sort((p, q) => q - p); return (x + 0.05) / (y + 0.05); };
const mixRgb = (a, b, k) => [0, 1, 2].map((i) => a[i] * k + b[i] * (1 - k));

/**
 * LOOK-4b: the ink of a bubble is chosen against the colour it is really drawn in (the colour at the density over the feed
 * background), not against the opaque colour. Black or white, whichever reads better: 4.58 to 1 at the least on any colour.
 * `soft` is the ink drawn towards the bubble as far as it still reads 4.5: for the inner texts, the name and the time.
 */
export function bubbleInk(col, op, bg) {
  const shown = bg ? mixRgb(col, bg, op / 100) : col;
  const black = ratioRgb([0, 0, 0], shown);
  const white = ratioRgb([255, 255, 255], shown);
  const ink = white > black ? [255, 255, 255] : [0, 0, 0];
  let soft = ink;
  for (let k = 0.7; k <= 1.0001; k += 0.05) {
    const c = mixRgb(ink, shown, Math.min(1, k)).map(Math.round);
    if (ratioRgb(c, shown) >= 4.55) { soft = c; break; } // a margin: the colour is written as eight bits per channel
  }
  return { ink: white > black ? '#fff' : '#000', soft: hexOfRgb(soft) };
}

/** The radius moves while the shape is the theme's: the shape turns round, so that the move is seen. */
export function withRadius(l, radius) {
  return { ...l, radius, shape: l.shape === 'theme' ? 'round' : l.shape };
}

/** What goes on <html>: attributes (a flag is '') and variables. The default look is empty. */
export function lookView(l, ctx) {
  const attrs = {};
  const vars = {};
  if (l.side === 'left') attrs['data-look-side'] = 'left';
  if (l.gap > 0) { attrs['data-look-gap'] = ''; vars['--look-gap'] = l.gap + 'px'; }
  if (!l.avatars) attrs['data-look-noav'] = '';
  if (!l.names) attrs['data-look-nonames'] = '';
  if (!l.time) attrs['data-look-notime'] = '';
  if (l.shape !== 'theme') {
    attrs['data-look-shape'] = l.shape;
    vars['--look-r'] = l.radius + 'px';
    vars['--look-c'] = Math.max(5, Math.round(l.radius * 0.7)) + 'px';
  }
  if (l.font !== 'theme') { attrs['data-look-font'] = ''; vars['--look-font'] = FONTS[l.font]; }
  if (l.size > 0) { attrs['data-look-size'] = ''; vars['--look-fs'] = l.size + 'px'; }
  if (l.inCol || l.op < 100) attrs['data-look-in'] = '';
  if (l.outCol || l.op < 100) attrs['data-look-out'] = '';
  if (l.inCol) { attrs['data-look-incol'] = ''; vars['--look-in'] = l.inCol; }
  if (l.outCol) { attrs['data-look-outcol'] = ''; vars['--look-out'] = l.outCol; }
  if (l.op < 100) vars['--look-op'] = l.op + '%';
  for (const [side, hex, theme] of [['in', l.inCol, ctx && ctx.bubbleIn], ['out', l.outCol, ctx && ctx.bubbleOut]]) {
    const col = hex ? rgbOf(hex) : l.op < 100 ? theme : null;
    if (!col) {
      if (hex) vars[`--look-${side}-ink`] = readableInk(hex); // no reader of the page: against the opaque colour
      if (hex) vars[`--look-${side}-sub`] = bubbleInk(rgbOf(hex), 100).soft;
      if (hex) attrs[`data-look-${side}ink`] = '';
      continue;
    }
    const k = bubbleInk(col, l.op, ctx && ctx.bg);
    attrs[`data-look-${side}ink`] = '';
    vars[`--look-${side}-ink`] = k.ink;
    vars[`--look-${side}-sub`] = k.soft;
  }
  return { attrs, vars };
}

function load() {
  try { return validLook(JSON.parse(localStorage.getItem(LOOK_KEY) || '{}')); } catch (_) { return { ...LOOK_DEFAULT }; }
}

const base = writable(load());
const isDefault = (l) => Object.keys(LOOK_DEFAULT).every((k) => l[k] === LOOK_DEFAULT[k]);

/** The store keeps only what is valid; a look equal to the default leaves no key behind. */
export const look = {
  subscribe: base.subscribe,
  set(v) { base.set(validLook(v)); },
  update(fn) { base.set(validLook(fn(get(base)))); },
};

/**
 * The colours the bubbles are drawn over, read from the page as it is now: the feed background and the two theme bubbles.
 * A token that is not a plain colour (a gradient) is left out; a missing background means "no reader".
 */
export function readPageColours() {
  if (typeof document === 'undefined') return null;
  try {
    const host = document.querySelector('.chat-screen') || document.body;
    const p = document.createElement('i');
    host.appendChild(p);
    const num = (s) => (String(s).match(/-?[0-9]*[.]?[0-9]+(?:e-?\d+)?/g) || []).map(Number);
    const read = (token) => {
      p.style.color = 'rgb(1, 2, 3)';
      p.style.color = `var(${token})`;
      const s = getComputedStyle(p).color;
      const n = num(s);
      if (/^rgba?\(/.test(s)) { if (n.length === 3 && n[0] === 1 && n[1] === 2 && n[2] === 3) return null; return [n[0], n[1], n[2], n.length > 3 ? n[3] : 1]; }
      if (/^color\(srgb /.test(s)) return [n[0] * 255, n[1] * 255, n[2] * 255, n.length > 3 ? n[3] : 1];
      return null;
    };
    const bgA = read('--bg');
    const inA = read('--bubble-in');
    const outA = read('--bubble-out');
    p.remove();
    if (!bgA) return null;
    const flat = (c, under) => [0, 1, 2].map((i) => c[i] * c[3] + under[i] * (1 - c[3]));
    const bg = flat(bgA, [0, 0, 0]);
    return { bg, bubbleIn: inA ? flat(inA, bg) : null, bubbleOut: outA ? flat(outA, bg) : null };
  } catch (_) { return null; }
}

let applied = [];
function paint(l) {
  try {
    const root = document.documentElement;
    for (const a of applied) { root.removeAttribute(a); root.style.removeProperty(a); }
    const { attrs, vars } = lookView(l, readPageColours());
    for (const [k, v] of Object.entries(attrs)) root.setAttribute(k, v);
    for (const [k, v] of Object.entries(vars)) root.style.setProperty(k, v);
    applied = [...Object.keys(attrs), ...Object.keys(vars)];
  } catch (_) { /* no document */ }
}

base.subscribe((l) => {
  paint(l);
  try {
    if (isOverlay()) { /* a look of a group: not saved */ } else if (isDefault(l)) localStorage.removeItem(LOOK_KEY);
    else localStorage.setItem(LOOK_KEY, JSON.stringify(l));
  } catch (_) { /* private mode */ }
});

/** The page changed under the look (a theme, a scheme, a chat opened): the ink is worked out again against the new background. */
export function refreshLook() {
  paint(get(base));
}

export function resetLook() {
  base.set({ ...LOOK_DEFAULT });
}
