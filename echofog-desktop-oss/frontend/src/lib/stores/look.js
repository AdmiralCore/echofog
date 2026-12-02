import { writable } from 'svelte/store';
// The look of messages. Stub: filled in by the implementation commit.
export const LOOK_KEY = 'echofog.look';
export const LOOK_DEFAULT = {};
export const FONTS = {};
export function validLook(_v) { return {}; }
export function lookView(_l) { return { attrs: {}, vars: {} }; }
export function withRadius(l, _r) { return l; }
export function readableInk(_hex) { return ''; }
export const look = writable({});
export function resetLook() {}
