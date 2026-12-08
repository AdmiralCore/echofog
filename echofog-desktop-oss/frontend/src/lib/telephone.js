// The client side of docs/protocol/v2/telephone.md, the broken telephone game: the metadata a start and the moves
// travel in, the limits, the slideshow of the result and the countdown of a turn. Pure functions. The node is the judge
// of what counts (App.PhoneGame); nothing here decides who may move, it only writes what the node will check again.

import { encodeDoodle, parseDoodle, MAX_META } from './doodles.js';

export const PHONE_VERSION = 1;
export const PHONE_LIMITS = Object.freeze({
  minPlayers: 3,
  maxPlayers: 8,
  maxWord: 40,
  drawMs: 120_000,
  wordMs: 45_000,
  tolMs: 10_000,
  minPauseMs: 1000, // between slides: nothing flashes more than three times a second
  pauseMs: 2500,
});

const HEX32 = /^[0-9a-f]{32}$/;
const HEX64 = /^[0-9a-f]{64}$/;
const KINDS = new Set(['start', 'draw', 'word', 'skip', 'leave']);

/** The game member of a message's metadata, or null: an old client, another version, a void block, a drawing. */
export function parsePhone(meta) {
  if (typeof meta !== 'string' || !meta) return null;
  let top;
  try { top = JSON.parse(meta); } catch (_) { return null; }
  if (!top || typeof top !== 'object' || Array.isArray(top) || top.doodle !== undefined) return null;
  const p = top.phone;
  if (!p || typeof p !== 'object' || Array.isArray(p) || p.v !== PHONE_VERSION || !KINDS.has(p.k)) return null;
  return p;
}

export function validWord(w) {
  if (typeof w !== 'string' || !w || w.trim() !== w) return false;
  if ([...w].length > PHONE_LIMITS.maxWord) return false;
  return !/[\u0000-\u001f\u007f-\u009f]/.test(w);
}

/** The metadata of a start. players are node ids in the order of play, the starter first. */
export function startMetadata(players, word) {
  const ok = Array.isArray(players) && players.length >= PHONE_LIMITS.minPlayers && players.length <= PHONE_LIMITS.maxPlayers
    && new Set(players).size === players.length && players.every((p) => HEX64.test(p));
  if (!ok) throw new Error('telephone: players: 3 to 8 different nodes');
  if (!validWord(word)) throw new Error('telephone: word: 1 to 40 characters');
  return JSON.stringify({ phone: { v: PHONE_VERSION, k: 'start', players, word } });
}

/** The metadata of a move: kind is draw (strokes), word (word), or skip. */
export function moveMetadata({ game, kind, n, prev, strokes = [], word = '' }) {
  if (!HEX32.test(game) || !HEX32.test(prev) || !Number.isInteger(n) || n < 1 || n > 7) throw new Error('telephone: bad turn');
  const p = { v: PHONE_VERSION, k: kind, g: game, n, prev };
  if (kind === 'draw') {
    // strokes come from the editor (with points) or are already in the wire form (with p): either way the limits of
    // doodles.md are checked by the same reading a receiver has
    let d;
    try {
      d = strokes.length && strokes.every((x) => typeof x.p === 'string')
        ? { v: 1, layer: 0, strokes }
        : JSON.parse(encodeDoodle({ layer: 0, strokes })).doodle;
    } catch (_) { throw new Error('telephone: drawing is not valid'); }
    if (!d || !d.strokes || !d.strokes.length) throw new Error('telephone: drawing is empty');
    if (!parseDoodle(JSON.stringify({ doodle: d }))) throw new Error('telephone: drawing is not valid');
    p.d = d;
  } else if (kind === 'word') {
    if (!validWord(word)) throw new Error('telephone: word: 1 to 40 characters');
    p.w = word;
  } else if (kind !== 'skip') {
    throw new Error('telephone: unknown kind');
  }
  const meta = JSON.stringify({ phone: p });
  if (meta.length > MAX_META) throw new Error('telephone: drawing is too big');
  return meta;
}

export function leaveMetadata(game) {
  if (!HEX32.test(game)) throw new Error('telephone: bad game');
  return JSON.stringify({ phone: { v: PHONE_VERSION, k: 'leave', g: game } });
}

/** Seconds left of a turn on the receiver's clock (open: the node's {openedMs, limitMs}). Never below zero. */
export function secondsLeft(open, nowMs) {
  if (!open) return 0;
  return Math.max(0, Math.ceil((open.openedMs + open.limitMs - nowMs) / 1000));
}

/** When another player may skip the turn: after the limit and the tolerance, the starter first. */
export function skipAtMs(open, rank = 0) {
  return open.openedMs + open.limitMs + PHONE_LIMITS.tolMs + (rank > 0 ? 10_000 : 0) + 300;
}

/**
 * The slideshow of a finished chain. Under reduced motion nothing moves by itself: auto is false and a press goes on.
 * The pause between slides is never shorter than a second.
 */
export function slideshow(chain, reduced) {
  const slides = (chain || []).map((it, i) => ({ index: i, kind: it.kind, author: it.author || '', word: it.word || '', doodle: it.doodle || null, id: it.id || '' }));
  return { slides, auto: !reduced, pauseMs: Math.max(PHONE_LIMITS.minPauseMs, PHONE_LIMITS.pauseMs) };
}

/** A picture strip (PNG) of the chain: words and drawings in a row of cards. Returns a canvas; the caller saves it. */
export function stripCanvas(slides, paintDoodle, label) {
  const W = 320, H = 240, PAD = 12;
  const cols = Math.min(slides.length, 4);
  const rows = Math.ceil(slides.length / cols);
  const canvas = document.createElement('canvas');
  canvas.width = cols * (W + PAD) + PAD;
  canvas.height = rows * (H + PAD + 20) + PAD;
  const ctx = canvas.getContext('2d');
  ctx.fillStyle = '#ffffff';
  ctx.fillRect(0, 0, canvas.width, canvas.height);
  slides.forEach((s, i) => {
    const x = PAD + (i % cols) * (W + PAD);
    const y = PAD + Math.floor(i / cols) * (H + PAD + 20);
    ctx.fillStyle = '#f2f2f4';
    ctx.fillRect(x, y + 20, W, H);
    ctx.fillStyle = '#1b1b1f';
    ctx.font = '13px sans-serif';
    ctx.fillText(`${i + 1}. ${label(s.author)}`, x, y + 14);
    if (s.doodle) paintDoodle(ctx, s.doodle, x, y + 20, W, H);
    else {
      ctx.font = '22px sans-serif';
      ctx.textAlign = 'center';
      ctx.fillText(s.word, x + W / 2, y + 20 + H / 2, W - 16);
      ctx.textAlign = 'start';
    }
  });
  return canvas;
}
