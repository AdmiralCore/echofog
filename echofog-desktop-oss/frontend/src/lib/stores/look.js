import { writable, get } from 'svelte/store';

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

/** The radius moves while the shape is the theme's: the shape turns round, so that the move is seen. */
export function withRadius(l, radius) {
  return { ...l, radius, shape: l.shape === 'theme' ? 'round' : l.shape };
}

/** What goes on <html>: attributes (a flag is '') and variables. The default look is empty. */
export function lookView(l) {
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
  if (l.inCol) { attrs['data-look-incol'] = ''; vars['--look-in'] = l.inCol; vars['--look-in-ink'] = readableInk(l.inCol); }
  if (l.outCol) { attrs['data-look-outcol'] = ''; vars['--look-out'] = l.outCol; vars['--look-out-ink'] = readableInk(l.outCol); }
  if (l.op < 100) vars['--look-op'] = l.op + '%';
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

let applied = [];
function paint(l) {
  try {
    const root = document.documentElement;
    for (const a of applied) { root.removeAttribute(a); root.style.removeProperty(a); }
    const { attrs, vars } = lookView(l);
    for (const [k, v] of Object.entries(attrs)) root.setAttribute(k, v);
    for (const [k, v] of Object.entries(vars)) root.style.setProperty(k, v);
    applied = [...Object.keys(attrs), ...Object.keys(vars)];
  } catch (_) { /* no document */ }
}

base.subscribe((l) => {
  paint(l);
  try {
    if (isDefault(l)) localStorage.removeItem(LOOK_KEY);
    else localStorage.setItem(LOOK_KEY, JSON.stringify(l));
  } catch (_) { /* private mode */ }
});

export function resetLook() {
  base.set({ ...LOOK_DEFAULT });
}
