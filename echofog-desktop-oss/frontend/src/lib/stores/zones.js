import { writable } from 'svelte/store';
// The background of the windows. Stub: filled in by the implementation commit.
export const ZONES_KEY = 'echofog.zones';
export const ZONE_IDS = [];
export const ZONES_DEFAULT = {};
export function validZones(_v) { return {}; }
export function zonesView(_z) { return { attrs: {}, vars: {} }; }
export function zoneStyle(_z) { return { bg: '', dim: 0, blur: 0, scale: 1 }; }
export const zones = writable({});
export function resetZones() {}
