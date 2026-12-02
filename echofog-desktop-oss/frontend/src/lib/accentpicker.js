import { hex2rgb, rgb2hex, rgb2hsl, hsl2rgb } from './color.js';
import { SKINS } from './skins.js';

/** The model of the accent sliders of the panel: two modes (Hue: hue, saturation, brightness; RGB), three channels each. */
export const DEFAULT_ACCENT = { dark: '#4fb8a6', light: '#1a7f6e' };

/** the accent a theme brings when the user has no own one */
export function themeAccent(skinId, scheme) {
  const s = SKINS.find((x) => x.id === skinId);
  if (s) return s.accent;
  return scheme === 'light' ? DEFAULT_ACCENT.light : DEFAULT_ACCENT.dark;
}

/** the three sliders: key, maximum, value, unit and the gradient of the track */
export function channels(mode, hsl, rgb) {
  if (mode === 'hsl') {
    const hues = [0, 60, 120, 180, 240, 300, 360].map((h) => `hsl(${h} 90% 55%)`).join(',');
    return [
      { key: 'h', max: 360, value: hsl[0], unit: '°', track: `linear-gradient(90deg,${hues})` },
      { key: 's', max: 100, value: hsl[1], unit: '%', track: `linear-gradient(90deg,hsl(${hsl[0]} 0% ${hsl[2]}%),hsl(${hsl[0]} 100% ${hsl[2]}%))` },
      { key: 'l', max: 100, value: hsl[2], unit: '%', track: `linear-gradient(90deg,#000,hsl(${hsl[0]} ${hsl[1]}% 50%),#fff)` },
    ];
  }
  return ['r', 'g', 'b'].map((key, i) => {
    const a = [...rgb];
    const b = [...rgb];
    a[i] = 0;
    b[i] = 255;
    return { key, max: 255, value: rgb[i], unit: '', track: `linear-gradient(90deg,rgb(${a.join(',')}),rgb(${b.join(',')}))` };
  });
}

/** channel `i` moved to `value`: the new colour and the hsl to keep (the hue is not lost when the colour is grey) */
export function fromChannel(mode, i, value, hsl, rgb) {
  if (mode === 'hsl') {
    const next = [...hsl];
    next[i] = value;
    return { hex: rgb2hex(hsl2rgb(next)), hsl: next };
  }
  const next = [...rgb];
  next[i] = value;
  return { hex: rgb2hex(next), hsl: rgb2hsl(next) };
}

/** '#rrggbb' from six digits typed with or without the hash, else '' */
export function parseHex(text) {
  const m = /^#?([0-9a-fA-F]{6})$/.exec(String(text).trim());
  return m ? '#' + m[1].toLowerCase() : '';
}

export { hex2rgb, rgb2hsl };
