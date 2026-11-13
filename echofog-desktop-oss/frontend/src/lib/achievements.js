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

export function cardOf(item, t) {
  return {};
}

export function cardFileName() {
  return '';
}

export function confettiAllowed(reduced) {
  return false;
}

export function confettiPieces(reduced, count = 80) {
  return [];
}
