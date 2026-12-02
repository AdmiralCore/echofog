import { writable } from 'svelte/store';

/** The switch "Effects of themes": true (default) or false. Saved only in localStorage. */
export const fxSwitch = writable(true);
/** 'on' | 'still' | 'off' by the switch and the motion level */
export const fxMode = writable('on');
/** the window is hidden */
export const windowHidden = writable(false);
/** a call with a picture is on (set by the layers from the call state) */
export const callBusyStore = writable(false);
/** true when the effects stand */
export const fxHaltedStore = writable(false);
