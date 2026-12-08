import { hex2rgb, rgb2hex, ink } from './color.js';

/**
 * Own accent colour. One variable, --accent, is the whole choice: the soft tint, the ring, the hover colour and the
 * own bubbles are worked out from it in CSS (skins.css, color-mix); the ink on the fill is chosen by brightness, and the
 * accent text (--accent-fg) is mixed toward the text colour until it reads on the background, 4.5 to 1.
 * Kept only on this device (stores/accent.js, key echofog.accent).
 */
export const ACCENT_KEY = 'echofog.accent';

/** '#rrggbb' (lower case) for #rgb or #rrggbb, else '' - the colour of the theme */
export function validAccent(v) {
  if (typeof v !== 'string' || !/^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.test(v)) return '';
  return rgb2hex(hex2rgb(v));
}

function lum([r, g, b]) {
  const f = (x) => { x /= 255; return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; };
  return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
}
function ratio(a, b) {
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}

/**
 * The accent as text on `bg` (both [r,g,b]): the accent itself when it reads, else mixed with `text` from 78 % accent
 * (as the sample of the design does) down to the text colour, whichever step is the first that reaches 4.5 to 1.
 * `bg2`, the plain background behind the panels, is held to as well, unless the text itself does not read on it
 * (a theme that paints a scene there and puts panels over it); so are the other surfaces in `more` (the rows on hover and the
 * chosen ones), on the same terms.
 */
export function readableFg(accent, bg, text, bg2, more) {
  const bgs = [bg];
  if (bg2 && ratio(text, bg2) >= 4.5) bgs.push(bg2);
  for (const m of more || []) if (ratio(text, m) >= 4.5) bgs.push(m);
  const a = hex2rgb(accent);
  const ok = (c) => bgs.every((b) => ratio(c, b) >= 4.5);
  if (ok(a)) return accent;
  for (let p = 78; p >= 0; p -= 2) {
    const mix = a.map((v, i) => Math.round(v * (p / 100) + text[i] * (1 - p / 100)));
    if (ok(mix)) return rgb2hex(mix);
  }
  return rgb2hex(text);
}

/** '' when `text` reads on `bubble`, else the ink ('#000' or '#fff') that reads better: the text of an own bubble */
export function bubbleInk(bubble, text) {
  if (ratio(text, bubble) >= 4.5) return '';
  return ratio([0, 0, 0], bubble) >= ratio([255, 255, 255], bubble) ? '#000' : '#fff';
}

/**
 * The variables set on <html> for an own accent. `c` is what the page shows now, all as [r,g,b]: `bg`, `surface` (the panel),
 * `surfaces` (the other two levels), `text`, and, when known, `bubble` and `bubbleText` (the own bubble with this accent and the
 * text on it). `c.chat` is the same as seen inside .chat-screen, which a theme may repaint: it gives --accent-fg-chat and
 * --bubble-out-text-chat, the values a theme that repaints .chat-screen reads there.
 */
export function accentTokens(hex, c) {
  const fg = (e) => readableFg(hex, e.surface || e.bg, e.text, e.bg, e.surfaces);
  const t = { '--accent': hex, '--accent-ink': ink(hex2rgb(hex)), '--accent-fg': fg(c) };
  if (c.bubble && c.bubbleText) {
    const k = bubbleInk(c.bubble, c.bubbleText);
    if (k) t['--bubble-out-text'] = k;
  }
  if (c.chat) {
    t['--accent-fg-chat'] = fg(c.chat);
    if (c.chat.bubble && c.chat.bubbleText) {
      const k = bubbleInk(c.chat.bubble, c.chat.bubbleText);
      if (k) t['--bubble-out-text-chat'] = k;
    }
  }
  return t;
}
