// The drawn glyph of each comment tone (STREAM-FX-1): our own small inline SVG, one per tone, in currentColor.
// No system emoji and no outside references, so a glyph draws the same everywhere and loads nothing.

const WRAP = (body) => `<svg viewBox="0 0 16 16" width="1em" height="1em" aria-hidden="true" focusable="false">${body}</svg>`;

const GLYPHS = {
  // joy: a grinning face
  joy: WRAP('<circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" stroke-width="1.4"/><path d="M4.8 9.2q3.2 3 6.4 0" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/><circle cx="5.8" cy="6.3" r="0.9" fill="currentColor"/><circle cx="10.2" cy="6.3" r="0.9" fill="currentColor"/>'),
  // shout: a burst
  shout: WRAP('<path d="M8 1.5l1.6 3.6 3.9-1.2-1.4 3.8 3.6 1.7-3.6 1.6 1.2 3.9-3.8-1.3L8 14.5 6.4 11l-3.8 1.3 1.2-3.9L.2 7.7 3.8 6 2.4 2.2l3.9 1.2z" fill="none" stroke="currentColor" stroke-width="1.2" stroke-linejoin="round"/>'),
  // cry: a face with a tear
  cry: WRAP('<circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" stroke-width="1.4"/><path d="M5 11q3-2.4 6 0" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/><path d="M11.4 7.2q-.9 1.8 0 2.4 .9-.6 0-2.4z" fill="currentColor"/>'),
  // sad: a face with a down turn
  sad: WRAP('<circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" stroke-width="1.4"/><path d="M5 11.2q3-2.2 6 0" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/><circle cx="5.8" cy="6.3" r="0.9" fill="currentColor"/><circle cx="10.2" cy="6.3" r="0.9" fill="currentColor"/>'),
  // scared: wide eyes
  scared: WRAP('<circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" stroke-width="1.4"/><circle cx="5.6" cy="6.4" r="1.6" fill="none" stroke="currentColor" stroke-width="1.2"/><circle cx="10.4" cy="6.4" r="1.6" fill="none" stroke="currentColor" stroke-width="1.2"/><ellipse cx="8" cy="11.2" rx="1.4" ry="1.8" fill="currentColor"/>'),
  // whisper: a small dotted speech mark
  whisper: WRAP('<circle cx="4" cy="8" r="1" fill="currentColor"/><circle cx="8" cy="8" r="1" fill="currentColor"/><circle cx="12" cy="8" r="1" fill="currentColor"/>'),
  // sarcasm: a sideways grin
  sarcasm: WRAP('<circle cx="8" cy="8" r="6.5" fill="none" stroke="currentColor" stroke-width="1.4"/><path d="M5 10.2q3 1.8 6-.6" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/><path d="M4.8 6.4l2 .6M11.2 6.4l-2 .6" stroke="currentColor" stroke-width="1.2" stroke-linecap="round"/>'),
  // love: a heart
  love: WRAP('<path d="M8 13.8L2.6 8.5a3.1 3.1 0 0 1 5.4-3.2 3.1 3.1 0 0 1 5.4 3.2z" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round"/>'),
  // mystic: a four-point star
  mystic: WRAP('<path d="M8 1.5q.9 4.8 6.5 6.5-5.6.9-6.5 6.5-.9-5.6-6.5-6.5Q7.1 6.3 8 1.5z" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"/>'),
};

/** The glyph (an inline SVG string) of a tone, or '' for no tone or an unknown one. */
export function toneGlyph(tone) {
  return Object.prototype.hasOwnProperty.call(GLYPHS, tone) ? GLYPHS[tone] : '';
}
