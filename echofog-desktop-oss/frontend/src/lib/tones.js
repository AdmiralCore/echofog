/**
 * Tones of a text message (docs/protocol/v2/tones.md). A tone is a member of the metadata JSON
 * object, `{"tone":"whisper"}`, next to a drawing; the text always stays the truth, so a client
 * that does not know the tone shows the text.
 *
 * Everything here is pure so it can be tested without a browser. The view decides only which tone
 * to show and whether motion is allowed; the message itself never changes.
 */
export const TONES = ['whisper', 'shout', 'cry', 'sad', 'scared', 'joy', 'sarcasm', 'love', 'mystic'];

/** The quick inputs of the spec: two characters, one tone each. */
export const QUICK = [
  { prefix: '!!', tone: 'shout' },
  { prefix: '..', tone: 'whisper' },
];

/** The tone of a metadata string, or '' when absent or not one this client knows. */
export function parseTone(meta) {
  if (!meta || typeof meta !== 'string') return '';
  let obj;
  try {
    obj = JSON.parse(meta);
  } catch (_) {
    return '';
  }
  if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return '';
  const name = obj.tone;
  return typeof name === 'string' && TONES.includes(name) ? name : '';
}

/** Metadata that carries one tone, or '' for a name this client does not know. */
export function toneMetadata(name) {
  return TONES.includes(name) ? JSON.stringify({ tone: name }) : '';
}

/** The metadata `meta` with its tone set to `name` ('' removes it); other members are kept. */
export function withTone(meta, name) {
  let obj = {};
  if (meta) {
    try {
      const v = JSON.parse(meta);
      if (v && typeof v === 'object' && !Array.isArray(v)) obj = v;
    } catch (_) { /* not JSON: the tone starts a fresh object */ }
  }
  if (name) obj.tone = name;
  else delete obj.tone;
  return Object.keys(obj).length ? JSON.stringify(obj) : '';
}

/**
 * Splits a quick input from the text. The two characters are removed only when real text follows
 * them; `!!` alone, `!!   `, `!!!` and `...` stay ordinary text. All the rest of the text is kept.
 */
export function quickInput(text) {
  const s = String(text ?? '');
  for (const { prefix, tone } of QUICK) {
    if (!s.startsWith(prefix)) continue;
    let rest = s.slice(prefix.length);
    if (rest.startsWith(' ')) rest = rest.slice(1);
    if (!rest.trim()) return { text: s, tone: '' };
    if (rest.startsWith(prefix[0])) return { text: s, tone: '' };
    return { text: rest, tone };
  }
  return { text: s, tone: '' };
}

/** What search looks at: the text and a file's name, never the metadata or the tone. */
export function searchText(m) {
  return ((m && m.file ? m.file.name + ' ' : '') + ((m && m.text) || '')).toLowerCase();
}

/**
 * The CSS classes of a tone: the static look always, the animation only when motion is allowed.
 * `reduced` is the system preference or the user's own switch (MSG-FUN-1).
 */
export function toneClass(tone, reduced = false) {
  if (!TONES.includes(tone)) return '';
  return 'tone tone-' + tone + (reduced ? ' still' : ' anim');
}
