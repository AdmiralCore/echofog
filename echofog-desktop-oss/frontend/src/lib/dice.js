// Fair dice and coin in a call (MSG-DICE-1, docs/protocol/v2/dice.md §14).
//
// The node does the roll: commitments, reveals, the check. The screen only draws what it is told, as the group
// event "calldice": a card for a roll that is under way, the result with the mark "verified" (a property of THIS
// node, with words, not colour alone), or a roll that did not count and why. Nothing here is a secret and nothing
// here decides a number.

/** The dice and the coin, as the node offers them. 2 is the coin. */
export const DICE_SIDES = [2, 4, 6, 8, 10, 12, 20];

/** The phases of the event the screen draws. */
export const DICE_PHASES = ['open', 'commit', 'close', 'result', 'void', 'uncheckable', 'info'];

/** Why a roll did not count (dice.md §14), and what a card says in words. */
export const VOID_REASONS = ['noreveal', 'left', 'late', 'mismatch', 'equivocation', 'twoviews', 'expired'];

/** At most this many rolls are drawn at once (dice.md §6.2). */
export const MAX_ROLLS = 2;

/** How long a finished roll stays on the screen, ms. */
export const SHOW_MS = { result: 12000, void: 9000, uncheckable: 9000, open: 30000, close: 30000, commit: 30000 };

/** How long the result takes to appear when motion is allowed, ms: not more than 1.5 s (dice.md §14). */
export const ROLL_MS = 1200;

/** Whether a number of sides is one of the seven. */
export function validSides(n) {
  return DICE_SIDES.includes(n);
}

/** The name of a die for a button: "d20", and "coin" is told by the label key instead. */
export function dieName(sides) {
  return sides === 2 ? 'coin' : `d${sides}`;
}

/** The i18n key of the name of a die or the coin. */
export function dieKey(sides) {
  return sides === 2 ? 'dice.coin' : 'dice.die';
}

/** The i18n key of the face of a coin: 1 is heads (орёл), 2 is tails (решка). */
export function coinFaceKey(value) {
  return value === 1 ? 'dice.coin.heads' : 'dice.coin.tails';
}

/** The i18n key of the reason a roll did not count. */
export function reasonKey(reason) {
  return VOID_REASONS.includes(reason) ? `dice.void.${reason}` : 'dice.void.other';
}

/** The static face of a result: what is drawn when nothing moves. A coin shows its side, a die its number. */
export function stillFace(sides, value) {
  if (sides === 2) return { kind: 'coin', side: value === 1 ? 'heads' : 'tails' };
  return { kind: 'die', n: value };
}

/** Whether the roll is drawn without moving: the system's reduce-motion, or the user's own switch. */
export function rollStill(systemReduced, userReduced) {
  return !!(systemReduced || userReduced);
}

/** The values a rolling die shows on its way to the result, so the animation never lies about the end. */
export function rollFrames(sides, value, count = 6) {
  const out = [];
  let x = (value * 7 + sides) % sides;
  for (let i = 0; i < count - 1; i++) {
    x = (x * 5 + 3) % sides;
    out.push(1 + x);
  }
  out.push(value);
  return out;
}

/** The card a roll makes from the event, or null when the event is not one the screen can draw. */
export function cardFrom(d) {
  if (!d || typeof d !== 'object' || typeof d.roll !== 'string' || !d.roll) return null;
  if (!validSides(d.sides) || !DICE_PHASES.includes(d.phase)) return null;
  const parts = Array.isArray(d.parts) ? d.parts.filter((p) => typeof p === 'string').slice(0, 16) : [];
  return {
    roll: d.roll,
    opener: typeof d.opener === 'string' ? d.opener : '',
    sides: d.sides,
    phase: d.phase,
    parts,
    value: Number.isInteger(d.value) ? d.value : 0,
    verified: d.verified === true,
    reroll: Number.isInteger(d.reroll) && d.reroll > 0 ? d.reroll : 0,
    reason: typeof d.reason === 'string' ? d.reason : '',
    atFault: Array.isArray(d.atFault) ? d.atFault.filter((p) => typeof p === 'string').slice(0, 16) : [],
    note: '',
  };
}

/**
 * The list of cards after an event. A card is made by the first event of its roll; later events change it. A result
 * is never taken back by a later event: "info" (another view of this roll existed) only adds a note to it. At most
 * MAX_ROLLS cards are kept, the oldest dropped first.
 */
export function reduceRolls(list, d) {
  const c = cardFrom(d);
  if (!c) return list;
  const at = list.findIndex((x) => x.roll === c.roll);
  if (at < 0) {
    if (c.phase === 'info') return list; // a note about a roll this screen never drew
    const next = [...list, c];
    return next.length > MAX_ROLLS ? next.slice(next.length - MAX_ROLLS) : next;
  }
  const cur = list[at];
  let merged;
  if (c.phase === 'info') {
    merged = { ...cur, note: c.reason || 'lateview' };
  } else if (cur.phase === 'result' || cur.phase === 'void') {
    return list; // a finished roll does not change
  } else {
    merged = { ...cur, ...c, parts: c.parts.length ? c.parts : cur.parts, opener: c.opener || cur.opener };
  }
  const next = list.slice();
  next[at] = merged;
  return next;
}

/** The list without a roll. */
export function dropRoll(list, roll) {
  return list.filter((x) => x.roll !== roll);
}

/** How long a card stays, ms. */
export function showFor(card) {
  return SHOW_MS[card.phase] || SHOW_MS.result;
}

/** The i18n keys the screen uses, for the test that lists them (every one exists in ru and en). */
export const DICE_KEYS = [
  'dice.title', 'dice.coin', 'dice.die', 'dice.coin.heads', 'dice.coin.tails', 'dice.roll', 'dice.rolling', 'dice.under', 'dice.by', 'dice.result',
  'dice.verified', 'dice.verified.hint', 'dice.uncheckable', 'dice.uncheckable.hint', 'dice.void', 'dice.void.noreveal', 'dice.void.left',
  'dice.void.late', 'dice.void.mismatch', 'dice.void.equivocation', 'dice.void.twoviews', 'dice.void.expired', 'dice.void.other', 'dice.reroll',
  'dice.took', 'dice.atFault', 'dice.lateview', 'dice.leftOut', 'dice.off', 'dice.tooMany', 'dice.underWay', 'dice.tooFast', 'dice.noCall',
  'dice.skip', 'dice.take', 'dice.close', 'dice.menu.off', 'dice.menu.on',
];
