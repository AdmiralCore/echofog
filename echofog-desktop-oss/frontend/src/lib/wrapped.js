// The recap of a group (docs/protocol/v2/wrapped.md): what the screen shows, what a card may carry, the periods
// that are offered and the device's own record of voice time. Nobody is named here: the core hands over numbers
// and "mine", and only a whitelist of fields ever reaches the canvas.

/** The pictures are vertical, 9:16. */
export const CARD_W = 1080;
export const CARD_H = 1920;

/** The items in display order. */
export const ITEMS = ['total', 'chatty', 'meme', 'night', 'combo', 'voice'];

export const GLYPHS = { total: '💬', chatty: '🗣️', meme: '😂', night: '🦉', combo: '🔥', voice: '🎧' };

/** One session in a call counts at most a day: a sleeping laptop is not 40 hours of talk. */
export const VOICE_CAP_MS = 24 * 3600_000;

const MAX_EMOJI_BYTES = 16;

/** An emoji of a reaction when it is one short grapheme; "" otherwise. */
export function shortEmoji(e) {
  if (typeof e !== 'string' || !e) return '';
  try {
    if (new TextEncoder().encode(e).length > MAX_EMOJI_BYTES) return '';
    if (typeof Intl !== 'undefined' && Intl.Segmenter) {
      const n = [...new Intl.Segmenter(undefined, { granularity: 'grapheme' }).segment(e)].length;
      if (n !== 1) return '';
    }
  } catch (_) {
    return '';
  }
  return e;
}

/** The value an item shows. */
export function valueOf(item, r, voiceMinutes) {
  switch (item) {
    case 'total': return r.messages | 0;
    case 'chatty': return (r.chatty && r.chatty.value) | 0;
    case 'meme': return (r.meme && r.meme.reactions) | 0;
    case 'night': return (r.night && r.night.value) | 0;
    case 'combo': return (r.combo && r.combo.value) | 0;
    case 'voice': return voiceMinutes | 0;
    default: return 0;
  }
}

/**
 * What the screen lists: only items that have something to show. Voice is the device's own minutes and is not
 * listed with the switch on; nothing is "mine" with the switch on.
 */
export function itemsOf(r, voiceMinutes, hidden) {
  const out = [];
  for (const id of ITEMS) {
    if (id === 'voice' && hidden) continue;
    const value = valueOf(id, r, voiceMinutes);
    if (value <= 0) continue;
    const mine = !hidden && !r.hidden && (id === 'chatty' || id === 'night' || id === 'combo') && !!(r[id] && r[id].mine);
    out.push({ id, value, mine, emoji: id === 'meme' ? shortEmoji(r.meme && r.meme.emoji) : '' });
  }
  return out;
}

/**
 * The card model: a whitelist of fields (docs/protocol/v2/wrapped.md §4). Nothing from the log reaches it but
 * the numbers and, for the meme, one short emoji; no key, address, name, group name or message text.
 */
export function cardOf(item, r, voiceMinutes, t, periodText) {
  const value = valueOf(item, r, voiceMinutes);
  return {
    item,
    title: t(`wrapped.${item}.title`),
    line: t(`wrapped.${item}.line`, { n: value }),
    period: periodText,
    value,
    emoji: item === 'meme' ? shortEmoji(r.meme && r.meme.emoji) : '',
    mine: !r.hidden && (item === 'chatty' || item === 'night' || item === 'combo') && !!(r[item] && r[item].mine),
    footer: t('wrapped.cardFooter'),
  };
}

/** The fixed file name of a saved card: it names the product, never a person. */
export function cardFileName() {
  return 'echofog-wrapped.png';
}

// ---- periods ------------------------------------------------------------------------------------------

/** The last 24 months, then the last 3 years, newest first, as "YYYY-MM" and "YYYY" (UTC). */
export function periodKeys(nowMs = Date.now()) {
  const d = new Date(nowMs);
  let y = d.getUTCFullYear();
  let m = d.getUTCMonth() + 1;
  const out = [];
  for (let i = 0; i < 24; i++) {
    out.push(`${y}-${String(m).padStart(2, '0')}`);
    m -= 1;
    if (m === 0) {
      m = 12;
      y -= 1;
    }
  }
  const y0 = d.getUTCFullYear();
  for (let i = 0; i < 3; i++) out.push(String(y0 - i));
  return out;
}

/** "March 2026" (in the person's language) or "2026". */
export function periodLabel(key, lang = 'en') {
  if (key.length === 4) return key;
  const [y, m] = key.split('-').map(Number);
  try {
    return new Intl.DateTimeFormat(lang === 'ru' ? 'ru-RU' : 'en-US', { month: 'long', year: 'numeric', timeZone: 'UTC' }).format(new Date(Date.UTC(y, m - 1, 1)));
  } catch (_) {
    return key;
  }
}

// ---- voice time: this device's own record, never sent anywhere --------------------------------------

const monthKey = (ms) => {
  const d = new Date(ms);
  return `${d.getUTCFullYear()}-${String(d.getUTCMonth() + 1).padStart(2, '0')}`;
};

/**
 * Adds one stay in a group's call to the record: milliseconds by "group|YYYY-MM", split at the month boundary
 * and capped at a day. A call outside a group, or one that took no time, adds nothing.
 */
export function addVoice(map, group, startMs, endMs) {
  if (!group || !(endMs > startMs)) return map;
  const out = { ...map };
  let from = startMs;
  const to = Math.min(endMs, startMs + VOICE_CAP_MS);
  while (from < to) {
    const d = new Date(from);
    const next = Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 1);
    const upto = Math.min(to, next);
    const k = `${group}|${monthKey(from)}`;
    out[k] = (out[k] || 0) + (upto - from);
    from = upto;
  }
  return out;
}

/** Whole minutes this device spent in the group's calls in a month ("YYYY-MM") or a year ("YYYY"). */
export function minutesFor(map, group, period) {
  let ms = 0;
  for (const [k, v] of Object.entries(map)) {
    if (!k.startsWith(`${group}|`)) continue;
    const when = k.slice(group.length + 1);
    if (when === period || (period.length === 4 && when.startsWith(`${period}-`))) ms += v;
  }
  return Math.floor(ms / 60_000);
}

const VOICE_KEY = 'echofog.wrappedVoice';

export function loadVoice(storage) {
  try {
    return JSON.parse((storage || localStorage).getItem(VOICE_KEY) || '{}') || {};
  } catch (_) {
    return {};
  }
}

export function saveVoice(map, storage) {
  try {
    (storage || localStorage).setItem(VOICE_KEY, JSON.stringify(map));
  } catch (_) { /* not kept */ }
}
