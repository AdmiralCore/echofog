import { writable, derived, get } from 'svelte/store';
import { level } from '../motion.js';
import { isOverlay } from '../look/overlay.js';
import { FX_KEY, fxMode as modeOf, fxHalted } from '../effects/rules.js';

/**
 * Effects of themes (LOOK-8): the switch "Effects of themes", and what follows from it.
 *  - fxSwitch: true (default) or false; saved only in localStorage ('off'; the default is not stored);
 *  - fxMode: 'on' | 'still' | 'off' by the switch and the motion mode (reduced motion = no layers at all);
 *  - windowHidden / callBusyStore: the window is hidden; a call with a picture is on;
 *  - fxHaltedStore: the effects stand now.
 * The root element gets data-fx ("on" | "still" | "off") and data-fx-halt, which effects.css follows.
 */
function load() {
  try { return localStorage.getItem(FX_KEY) !== 'off'; } catch (_) { return true; }
}
const sw = writable(load());

export const fxSwitch = {
  subscribe: sw.subscribe,
  set: (v) => sw.set(v === false || v === 'off' ? false : true),
  update(fn) { this.set(fn(get(sw))); },
};
sw.subscribe((on) => {
  try {
    if (isOverlay()) { /* a look of a group: not saved */ } else if (on) localStorage.removeItem(FX_KEY);
    else localStorage.setItem(FX_KEY, 'off');
  } catch (_) { /* private mode */ }
});

export const fxMode = derived([sw, level], ([on, l]) => modeOf(on, l));

export const windowHidden = writable(typeof document !== 'undefined' ? !!document.hidden : false);
if (typeof document !== 'undefined' && document.addEventListener) {
  document.addEventListener('visibilitychange', () => windowHidden.set(!!document.hidden));
}
export const callBusyStore = writable(false);

export const fxHaltedStore = derived([fxMode, windowHidden, callBusyStore], ([mode, hidden, call]) => fxHalted({ hidden, call, mode }));

if (typeof document !== 'undefined' && document.documentElement) {
  const root = document.documentElement;
  fxMode.subscribe((m) => { root.dataset.fx = m; });
  fxHaltedStore.subscribe((h) => { if (h) root.dataset.fxHalt = ''; else delete root.dataset.fxHalt; });
}
