// Test helper: a small reader of the colours of the style sheets (#rgb, #rrggbb, rgba(), color-mix(in srgb, ...), var(), transparent)
// and the contrast ratio, so that guards can read the tokens of every theme without a browser.
import { readFileSync } from 'node:fs';

// ---- tiny colour reader for the contrast guards: #rgb, #rrggbb, rgba(), color-mix(in srgb, ...), var(), transparent
export function split(s) {
  const out = [];
  let d = 0;
  let cur = '';
  for (const ch of s) {
    if (ch === '(') d++;
    if (ch === ')') d--;
    if (ch === ',' && d === 0) { out.push(cur.trim()); cur = ''; } else cur += ch;
  }
  out.push(cur.trim());
  return out;
}
export function color(v, vars, depth = 0) {
  v = String(v).trim();
  if (depth > 12) throw new Error('loop: ' + v);
  let m;
  if (v === 'transparent') return [0, 0, 0, 0];
  if ((m = v.match(/^var\((--[\w-]+)\)$/))) return color(vars[m[1]], vars, depth + 1);
  if ((m = v.match(/^#([0-9a-f]{3})$/i))) return [...m[1]].map((c) => parseInt(c + c, 16)).concat(1);
  if ((m = v.match(/^#([0-9a-f]{6})$/i))) return [0, 2, 4].map((i) => parseInt(m[1].slice(i, i + 2), 16)).concat(1);
  if ((m = v.match(/^rgba?\((.*)\)$/))) {
    const p = m[1].split(',').map(Number);
    return [p[0], p[1], p[2], p.length > 3 ? p[3] : 1];
  }
  if ((m = v.match(/^color-mix\(in srgb,(.*)\)$/))) {
    const [a, b] = split(m[1]);
    const pa = a.match(/^(.*?)\s+([\d.]+)%$/);
    const pb = b.match(/^(.*?)\s+([\d.]+)%$/);
    const wa = pa ? +pa[2] / 100 : pb ? 1 - +pb[2] / 100 : 0.5;
    const wb = pb ? +pb[2] / 100 : 1 - wa;
    const A = color(pa ? pa[1] : a, vars, depth + 1);
    const B = color(pb ? pb[1] : b, vars, depth + 1);
    const al = A[3] * wa + B[3] * wb;
    const ch = (i) => (al ? (A[i] * A[3] * wa + B[i] * B[3] * wb) / al : 0);
    return [ch(0), ch(1), ch(2), al];
  }
  throw new Error('cannot read colour: ' + v);
}
export const over = (c, bg) => [0, 1, 2].map((i) => c[i] * c[3] + bg[i] * (1 - c[3]));
export const lum = (c) => {
  const f = (x) => { x /= 255; return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; };
  return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]);
};
export const ratio = (a, b) => {
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
};

export function decls(body) {
  const o = {};
  for (const d of body.replace(/\/\*[\s\S]*?\*\//g, '').split(';')) {
    const i = d.indexOf(':');
    if (i > 0) o[d.slice(0, i).trim()] = d.slice(i + 1).trim();
  }
  return o;
}
export const rd = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
export function skinBlocks(css) {
  const o = {};
  for (const m of css.matchAll(/:root\[data-skin="([a-z]+)"\]\s*\{([^}]*)\}/g)) o[m[1]] = decls(m[2]);
  return o;
}
export function darkBase(appCss) {
  return decls(appCss.match(/:root,\s*:root\[data-theme="dark"\]\s*\{([^}]*)\}/)[1]);
}
export function lightBase(appCss) {
  return decls(appCss.match(/:root\[data-theme="light"\]\s*\{([^}]*)\}/)[1]);
}
export const toRgb = (c, bg) => over(c, bg);
