import { SKINS } from './skins.js';
import { PREVIEW } from './skinpreview.js';

/**
 * The cards of the theme grid: the 28 themes and two more for the looks the app had before themes. "System" is the plain
 * look that follows the system (light or dark); "Cream" is the plain light look. The Lamp is the plain dark look.
 */
const EXTRA = [
  { id: 'system', group: 0, before: 'lamp' },
  { id: 'cream', group: 0, after: 'light' },
];

function build() {
  const list = SKINS.filter((s) => !s.hidden).map((s) => ({ id: s.id, group: s.group, glass: s.glass }));
  for (const e of EXTRA) {
    const at = list.findIndex((c) => c.id === (e.before || e.after));
    list.splice(e.before ? at : at + 1, 0, { id: e.id, group: e.group, glass: false });
  }
  return list.map((c) => ({ ...c, preview: PREVIEW[c.id] }));
}

export const CARDS = build();

export function cardsOfGroup(g) {
  return CARDS.filter((c) => c.group === g);
}

/** the card that is on, from the chosen theme and the old choice (system / light / dark) */
export function activeCard(skinId, themePref) {
  if (skinId && skinId !== 'default' && SKINS.some((s) => s.id === skinId)) return skinId;
  if (themePref === 'system') return 'system';
  if (themePref === 'light') return 'cream';
  return 'lamp';
}

/** puts a card on: `stores` is { skin, theme } (the stores of the theme and of the scheme) */
export function pickCard(id, { skin, theme }) {
  if (!CARDS.some((c) => c.id === id)) return;
  if (id === 'system' || id === 'cream') {
    skin.set('default');
    theme.set(id === 'system' ? 'system' : 'light');
  } else {
    skin.set(id);
  }
}
