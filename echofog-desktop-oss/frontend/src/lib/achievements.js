// The drawing data of an achievement card (docs/protocol/v2/achievements.md §6). Only the title,
// the one-line rule, the progress and a fixed footer reach the canvas: no key, address, peer id,
// conversation id, group or contact name, file name or message text.

export const GLYPHS = {
  'messages-1000': '✉️',
  'midnight-50': '🌙',
  'combo-master': '🔥',
  'year-together': '🗓️',
  'first-call': '📞',
  'circle-10': '🫂',
};

/** The card model: a whitelist of fields, nothing from the log but the achievement itself. */
export function cardOf(item, t) {
  return {
    title: t(`ach.${item.id}.title`),
    hint: t(`ach.${item.id}.hint`),
    progress: t('ach.cardProgress', { done: item.progress, goal: item.goal }),
    glyph: GLYPHS[item.id] || '★',
    footer: t('ach.cardFooter'),
  };
}

/** The fixed file name of a saved card: it names the product, never the person. */
export function cardFileName() {
  return 'echofog-achievement.png';
}

/** The opening may animate only when neither the system nor the person asked for less motion. */
export function confettiAllowed(reduced) {
  return !reduced;
}

const COLORS = ['#ffd166', '#ff8fab', '#7bdff2', '#b8f2a0', '#cdb4db', '#ffb703'];

/**
 * Pieces for the full-screen opening. Decoration only: the values are a pure function of the
 * index, so a redraw does not reshuffle the screen. An empty list is the static variant.
 */
export function confettiPieces(reduced, count = 80) {
  if (reduced) return [];
  const out = [];
  for (let i = 0; i < count; i++) {
    out.push({
      x: (i * 37 + 11) % 100,
      delay: ((i * 97) % 1000) / 1000,
      duration: 2.2 + ((i * 13) % 90) / 100,
      drift: ((i * 29) % 41) - 20,
      rotate: (i * 53) % 720,
      size: 5 + (i % 5) * 2,
      color: COLORS[i % COLORS.length],
    });
  }
  return out;
}
