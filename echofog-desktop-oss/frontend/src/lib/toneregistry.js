/**
 * The one registry of the tones of a text message (docs/protocol/v2/tones.md): the chat bubble, the comments over the
 * stream and both tone lists draw from here. A new tone is one entry below and its word in i18n/ns/chats.js
 * ('chats.tone.<name>', in both languages). The names are the codes on the wire and never change.
 *
 * An entry:
 *   name     the code;
 *   glyph    our own inline SVG in currentColor (no system emoji, no outside reference);
 *   style    the static look, what stays when motion is off;
 *   frames   the keyframes of the movement (transform, opacity, text-shadow only: the block never moves);
 *   run      the rest of the animation shorthand;
 *   stagger  ms between one letter and the next (0 or none: all letters at once);
 *   moves    what moves: '.g' (each letter, the default) or '.w' (each word);
 *   deco     an extra drawn thing: 'flames' behind the letters, 'hearts' after them;
 *   css      more rules of this tone; `&` stands for the tone's own selector;
 *   more     more keyframes of this tone, by name.
 *
 * Everything here is pure; components/ToneText.svelte is the one place that puts it on the screen.
 */
import { splitGraphemes } from './overlay.js';

const WRAP = (body) => `<svg viewBox="0 0 16 16" width="1em" height="1em" aria-hidden="true" focusable="false">${body}</svg>`;
const FACE = '<circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" stroke-width="1.4"/>';
const EYES = '<circle cx="5.8" cy="6.3" r="0.9" fill="currentColor"/><circle cx="10.2" cy="6.3" r="0.9" fill="currentColor"/>';
const LINE = (d, w = 1.4) => `<path d="${d}" fill="none" stroke="currentColor" stroke-width="${w}" stroke-linecap="round" stroke-linejoin="round"/>`;

export const TONE_REGISTRY = [
  {
    name: 'whisper',
    glyph: WRAP('<circle cx="4" cy="8" r="1" fill="currentColor"/><circle cx="8" cy="8" r="1" fill="currentColor"/><circle cx="12" cy="8" r="1" fill="currentColor"/>'),
    style: { fontSize: '0.86em', opacity: '0.65' },
    frames: '0%, 100% { opacity: 0.55; } 50% { opacity: 1; }',
    run: '2.2s ease-in-out infinite',
  },
  {
    name: 'shout',
    glyph: WRAP(LINE('M8 1.5l1.6 3.6 3.9-1.2-1.4 3.8 3.6 1.7-3.6 1.6 1.2 3.9-3.8-1.3L8 14.5 6.4 11l-3.8 1.3 1.2-3.9L.2 7.7 3.8 6 2.4 2.2l3.9 1.2z', 1.2)),
    style: { fontSize: '1.25em', fontWeight: '800' },
    frames: '0%, 100% { transform: translate(0, 0) rotate(0); } 25% { transform: translate(-1px, -1px) rotate(-1.5deg); } 75% { transform: translate(1px, 0) rotate(1.5deg); }',
    run: '0.38s ease-in-out infinite',
    stagger: 20,
    moves: '.w', // a moving letter would paint its light edge over its own fire
    deco: 'flames',
    // fire: a yellow-to-red gradient on the letters; over the video a still copy of the letter behind it gives a light edge
    css: [
      '& { isolation: isolate; position: relative; }',
      '& .g:not(.tg):not(.em) { position: relative; background: linear-gradient(#ffe34d, #ff3b00); -webkit-background-clip: text; background-clip: text; color: transparent; text-shadow: none; }',
      '&.chat .g:not(.tg):not(.em) { background-image: linear-gradient(#ffb000, #e02800); }',
      '&.video .g:not(.tg):not(.em)::before { content: attr(data-ch); position: absolute; left: 0; top: 0; z-index: -1; color: #fff3c4; -webkit-text-stroke: 3px #fff3c4; text-shadow: 0 0 4px rgba(0, 0, 0, 0.95), 0 2px 6px rgba(0, 0, 0, 0.9); }',
      '& .flame { position: absolute; bottom: 0; width: 0.3em; height: 0.6em; z-index: -2; opacity: 0.85; transform-origin: bottom center; pointer-events: none; }',
      '&.anim .flame { animation: tone-flame 0.5s ease-in-out infinite alternate; animation-delay: calc(var(--i) * -0.13s); }',
    ],
    more: { 'tone-flame': '0% { transform: scaleY(0.72); opacity: 0.75; } 100% { transform: scaleY(1.06); opacity: 1; }' },
  },
  {
    name: 'cry',
    glyph: WRAP(FACE + LINE('M5 11q3-2.4 6 0') + '<path d="M11.4 7.2q-.9 1.8 0 2.4 .9-.6 0-2.4z" fill="currentColor"/>'),
    style: { color: '#8ab4ff' },
    frames: '0% { transform: translateY(0); opacity: 1; } 100% { transform: translateY(6px); opacity: 0.45; }',
    run: '1.6s ease-in infinite',
    stagger: 60,
  },
  {
    name: 'sad',
    glyph: WRAP(FACE + LINE('M5 11.2q3-2.2 6 0') + EYES),
    style: { color: '#9aa0a6', opacity: '0.85', transform: 'translateY(2px)' },
    frames: '0% { transform: translateY(0); } 100% { transform: translateY(3px); }',
    run: '2.4s ease-in-out infinite alternate',
  },
  {
    name: 'scared',
    glyph: WRAP(FACE + '<circle cx="5.6" cy="6.4" r="1.6" fill="none" stroke="currentColor" stroke-width="1.2"/><circle cx="10.4" cy="6.4" r="1.6" fill="none" stroke="currentColor" stroke-width="1.2"/><ellipse cx="8" cy="11.2" rx="1.4" ry="1.8" fill="currentColor"/>'),
    style: { color: '#e8e8f0', opacity: '0.75', letterSpacing: '-0.02em' },
    frames: '0%, 100% { transform: translate(0, 0); } 33% { transform: translate(1px, -0.8px); } 66% { transform: translate(-1px, 0.8px); }',
    run: '0.18s linear infinite',
    stagger: 30,
  },
  {
    name: 'joy',
    glyph: WRAP(FACE + LINE('M4.8 9.2q3.2 3 6.4 0') + EYES),
    style: { color: '#ffd166' },
    frames: '0%, 100% { transform: translateY(0); } 50% { transform: translateY(-4px); }',
    run: '1.1s ease-in-out infinite',
    stagger: 90,
  },
  {
    name: 'sarcasm',
    glyph: WRAP(FACE + LINE('M5 10.2q3 1.8 6-.6') + '<path d="M4.8 6.4l2 .6M11.2 6.4l-2 .6" stroke="currentColor" stroke-width="1.2" stroke-linecap="round"/>'),
    style: { fontStyle: 'italic', transform: 'rotate(-1deg)' },
    frames: '0%, 100% { transform: skewX(-8deg); } 50% { transform: skewX(-3deg) rotate(1.5deg); }',
    run: '2s ease-in-out infinite',
  },
  {
    name: 'love',
    glyph: WRAP(LINE('M8 13.8L2.6 8.5a3.1 3.1 0 0 1 5.4-3.2 3.1 3.1 0 0 1 5.4 3.2z')),
    style: { color: '#ff8fb8' },
    frames: '0%, 100% { transform: scale(1); } 50% { transform: scale(1.14); }',
    run: '1s ease-in-out infinite',
    stagger: 70,
    deco: 'hearts',
    css: [
      '& .tone-hearts { display: inline-block; margin-left: 0.25em; font-size: 0.9em; color: #ff5f9e; }',
      '&.anim .tone-hearts { animation: tone-heart 2.6s ease-out infinite; }',
    ],
    more: { 'tone-heart': '0% { transform: translateY(1px); opacity: 0.2; } 35% { opacity: 1; } 100% { transform: translateY(-9px); opacity: 0; }' },
  },
  {
    name: 'mystic',
    glyph: WRAP(LINE('M8 1.5q.9 4.8 6.5 6.5-5.6.9-6.5 6.5-.9-5.6-6.5-6.5Q7.1 6.3 8 1.5z', 1.3)),
    style: { textShadow: '0 0 8px #b388ff', letterSpacing: '0.07em' },
    frames: '0%, 100% { opacity: 0.65; text-shadow: 0 0 4px #b388ff; } 50% { opacity: 1; text-shadow: 0 0 14px #b388ff; }',
    run: '1.6s ease-in-out infinite',
    stagger: 40,
  },
];

/** The entry of a tone, or null for no tone or one this client does not know. */
export const toneEntry = (name) => TONE_REGISTRY.find((e) => e.name === name) || null;

/** The word of a tone in the interface. */
export const toneLabelKey = (name) => 'chats.tone.' + name;

/** The glyph (an inline SVG string) of a tone, or ''. */
export const toneGlyph = (name) => toneEntry(name)?.glyph || '';

/** The static look of a tone as camel-case CSS properties; an unknown tone changes nothing. */
export const toneStyle = (name) => ({ ...(toneEntry(name)?.style || {}) });

/**
 * The static look as a style attribute. Over the video the colour is the tone's own; on a surface of the theme
 * ('chat') it is mixed with the theme's text colour, so that a light theme keeps it readable.
 */
export function toneStyleString(name, surface = 'chat') {
  return Object.entries(toneStyle(name)).map(([k, v]) => {
    const prop = k.replace(/[A-Z]/g, (m) => '-' + m.toLowerCase());
    const value = prop === 'color' && surface !== 'video' ? `color-mix(in srgb, ${v} 70%, var(--text))` : v;
    return `${prop}: ${value}`;
  }).join('; ');
}

const BASE = [
  '.tone-text { display: inline-block; max-width: 100%; }',
  '.tone-text .w { display: inline-block; max-width: 100%; }',
  '.tone-text .g { display: inline-block; }',
  '.tone-text .tg { width: 1.1em; height: 1.1em; vertical-align: -0.2em; margin-right: 0.25em; }',
  '.tone-text .tg svg { display: block; width: 100%; height: 100%; }',
];

/** The style sheet of every tone of `list`. */
export function toneCss(list = TONE_REGISTRY) {
  const rules = [...BASE];
  const frames = [];
  for (const e of list) {
    const own = `.tone-text.tone-${e.name}`;
    const delay = e.stagger ? ` animation-delay: calc(var(--i, 0) * ${e.stagger}ms);` : '';
    const moves = e.moves === '.w' ? `${own}.anim .w, ${own}.anim .tg` : `${own}.anim .g`;
    rules.push(`${moves} { animation: tone-${e.name} ${e.run};${delay} }`);
    for (const r of e.css || []) rules.push(r.replace(/&/g, own));
    frames.push(`@keyframes tone-${e.name} { ${e.frames} }`);
    for (const [name, body] of Object.entries(e.more || {})) frames.push(`@keyframes ${name} { ${body} }`);
  }
  // the person's own switch (the class) and the system's setting: nothing moves, the look stays
  rules.push('.tone-text.still, .tone-text.still * { animation: none !important; }');
  return [...rules, ...frames, '@media (prefers-reduced-motion: reduce) { .tone-text, .tone-text * { animation: none !important; } }'].join('\n');
}

const LETTERS_MAX = 140; // up to this many graphemes every letter moves on its own
const WORDS_MAX = 600; // up to this many every word does; a longer text moves as one piece
const EMOJI = /\p{Extended_Pictographic}|\p{Regional_Indicator}/u;
const NOT_EMOJI = /^[©®™]$/u;
const isEmoji = (ch) => EMOJI.test(ch) && !NOT_EMOJI.test(ch);

/**
 * The text of a toned message cut into what moves. `parts` are pieces of the text ({ text, href?, title?, mark? });
 * each gets `chunks`: { space } is plain white space, { word: [{ ch, emoji, i }] } is a word that does not break
 * between its boxes (`i` counts them across the parts, for the stagger). The text itself is never changed.
 */
export function toneUnits(parts) {
  const total = parts.reduce((n, p) => n + splitGraphemes(p.text).length, 0);
  let i = 0;
  const box = (ch) => ({ ch, emoji: isEmoji(ch), i: i++ });
  return parts.map((p) => {
    const rest = { href: p.href, title: p.title, mark: p.mark, ...(p.cls ? { cls: p.cls } : {}) };
    if (total > WORDS_MAX) return { ...rest, chunks: p.text ? [{ word: [{ ch: p.text, emoji: false, i: i++ }] }] : [] };
    const chunks = p.text.split(/(\s+)/u).filter(Boolean).map((s) => {
      if (/^\s+$/u.test(s)) return { space: s };
      return { word: total > LETTERS_MAX ? [box(s)] : splitGraphemes(s).map(box) };
    });
    return { ...rest, chunks };
  });
}
