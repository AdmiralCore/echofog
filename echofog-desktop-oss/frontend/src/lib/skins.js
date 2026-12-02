// Registry of colour themes ("skins"): id, group, colour scheme, accent, glass panels. The names are texts (ns/look.js), the
// token blocks are in src/skins.css. A theme sits on <html data-skin="<id>"> over the scheme (data-theme="dark|light").
// The Lamp is the current dark look: it has no block and no data-skin. Nothing here reaches the network or the core.
export const SKIN_KEY = 'echofog.skin';
export const DEFAULT_SKIN = 'default';
export const SKIN_GROUPS = [0, 1, 2, 3];
export const SKINS = [
  { id: 'lamp', group: 0, scheme: 'dark', accent: '#4fb8a6', glass: false },
  { id: 'graphite', group: 0, scheme: 'dark', accent: '#5b8cff', glass: false },
  { id: 'midnight', group: 0, scheme: 'dark', accent: '#9b8cff', glass: false },
  { id: 'light', group: 0, scheme: 'light', accent: '#2563eb', glass: false },
  { id: 'fog', group: 0, scheme: 'dark', accent: '#7fd4e6', glass: false },
  { id: 'inferno', group: 1, scheme: 'dark', accent: '#ff5a1f', glass: false },
  { id: 'heaven', group: 1, scheme: 'light', accent: '#e0a81c', glass: false },
  { id: 'medieval', group: 1, scheme: 'dark', accent: '#b3352a', glass: false },
  { id: 'cosmos', group: 1, scheme: 'dark', accent: '#8f7bff', glass: true },
  { id: 'neon', group: 1, scheme: 'dark', accent: '#ff2bd6', glass: false },
  { id: 'sakura', group: 1, scheme: 'light', accent: '#e8588f', glass: false },
  { id: 'term', group: 1, scheme: 'dark', accent: '#00ff66', glass: false },
  { id: 'gold', group: 1, scheme: 'dark', accent: '#d4af55', glass: false },
  { id: 'meadow', group: 2, scheme: 'light', accent: '#2f9e57', glass: true },
  { id: 'forest', group: 2, scheme: 'dark', accent: '#9bd65a', glass: true },
  { id: 'peaks', group: 2, scheme: 'dark', accent: '#ff9e7a', glass: true },
  { id: 'rainy', group: 2, scheme: 'dark', accent: '#ffb86b', glass: true },
  { id: 'winter', group: 2, scheme: 'dark', accent: '#8fd3ff', glass: true },
  { id: 'storm', group: 2, scheme: 'dark', accent: '#6aa8ff', glass: false },
  { id: 'aurora', group: 2, scheme: 'dark', accent: '#4dffc3', glass: false },
  { id: 'sunset', group: 2, scheme: 'dark', accent: '#ffb347', glass: true },
  { id: 'ocean', group: 2, scheme: 'dark', accent: '#2fd8c8', glass: true },
  { id: 'blocks', group: 3, scheme: 'dark', accent: '#5fb83a', glass: false, hidden: true },
  { id: 'castle', group: 3, scheme: 'dark', accent: '#e2b64f', glass: false },
  { id: 'nord', group: 3, scheme: 'dark', accent: '#d9d4c7', glass: true },
  { id: 'arena', group: 3, scheme: 'dark', accent: '#ff3b47', glass: false },
  { id: 'waste', group: 3, scheme: 'dark', accent: '#f2c230', glass: true },
  { id: 'arcade', group: 3, scheme: 'dark', accent: '#ffd400', glass: false },
];
// hidden: true keeps a theme known (a saved choice still applies) but out of the panel; "Blocks" waits for LOOK-11 (panels with a shadow)
const BY_ID = new Map(SKINS.map((s) => [s.id, s]));

/** the id when it is a known theme, else 'default' (the look without a chosen theme) */
export function validSkin(v) {
  return typeof v === 'string' && BY_ID.has(v) ? v : DEFAULT_SKIN;
}

/** 'dark' | 'light' of a theme, null for anything else */
export function skinScheme(id) {
  return typeof id === 'string' && BY_ID.has(id) ? BY_ID.get(id).scheme : null;
}
