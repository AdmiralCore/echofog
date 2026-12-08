import { writable } from 'svelte/store';
import { SKIN_KEY, DEFAULT_SKIN, validSkin } from '../skins.js';
import { DUR } from '../motion.js';
import { isOverlay } from '../look/overlay.js';

/**
 * Colour theme ("skin"): one of the ids of lib/skins.js, or 'default' - the look of app.css with the scheme
 * of lib/stores/theme.js (system / light / dark). A chosen theme lands on <html data-skin="<id>">, and its scheme
 * decides data-theme (theme.js reads this store). The Lamp is the current dark look: it sets the scheme and no
 * attribute. public/theme-boot.js applies the saved choice before the first paint. Saved only in localStorage;
 * a value that is not a known id is the default look.
 */
export function loadSkin() {
  try {
    return validSkin(localStorage.getItem(SKIN_KEY));
  } catch (_) {
    return DEFAULT_SKIN;
  }
}

const store = writable(loadSkin());

export const skin = {
  subscribe: store.subscribe,
  set: (v) => store.set(validSkin(v)),
  update: (fn) => store.update((cur) => validSkin(fn(cur))),
};

let first = true;
let animTimer;
store.subscribe((id) => {
  try {
    if (isOverlay()) { /* a look of a group: not the user's choice, not saved */ } else if (id === DEFAULT_SKIN) localStorage.removeItem(SKIN_KEY);
    else localStorage.setItem(SKIN_KEY, id);
  } catch (_) { /* private mode */ }
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  const attr = id === DEFAULT_SKIN || id === 'lamp' ? '' : id;
  if (!first && (root.dataset.skin || '') !== attr) {
    root.classList.add('theme-anim');
    clearTimeout(animTimer);
    animTimer = setTimeout(() => root.classList.remove('theme-anim'), DUR('--dur-slow') + DUR('--dur-instant'));
  }
  first = false;
  if (attr) root.dataset.skin = attr;
  else delete root.dataset.skin;
});
