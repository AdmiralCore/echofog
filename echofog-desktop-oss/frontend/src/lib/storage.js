// The Storage screen (STORE-1): what the app keeps on this computer. The numbers come from the core
// (GetStorageUsage); this file only turns them into what the screen shows.

const MB = 1024 * 1024;
const GB = 1024 * MB;

/** The ceiling of the media cache the person can pick, in bytes. "No limit" is a ceiling no disk reaches, not 0 (0 keeps nothing). */
export const NO_LIMIT = 1024 * GB;
export const LIMIT_CHOICES = [512 * MB, 1 * GB, 2 * GB, 5 * GB, 10 * GB, 50 * GB, NO_LIMIT];

/** The size up to which a picture or a video from a contact downloads by itself; 0 is "ask every time". */
export const AUTO_CHOICES = [0, 1 * MB, 5 * MB, 10 * MB, 25 * MB, 100 * MB];

/** What the bar and the list are made of, in the order shown. */
export const PARTS = [
  { key: 'media', color: 'var(--accent)' },
  { key: 'history', color: 'var(--info, #4a8fe0)' },
  { key: 'voice', color: 'var(--warn, #d9a441)' },
  { key: 'db', color: 'var(--muted)' },
  { key: 'logs', color: 'var(--faint)' },
];

/** The parts with something in them, with their share of the total in percent (at least 1 so a small one stays visible). */
export function parts(u) {
  const total = u && u.total > 0 ? u.total : 0;
  return PARTS.map((p) => ({ ...p, bytes: (u && u[p.key]) || 0 }))
    .filter((p) => p.bytes > 0)
    .map((p) => ({ ...p, pct: total ? Math.max(1, Math.round((p.bytes / total) * 100)) : 0 }));
}

/** How full the media cache is, 0..1. */
export function cacheFill(u) {
  if (!u || !(u.mediaLimit > 0)) return 0;
  return Math.min(1, (u.media || 0) / u.mediaLimit);
}

/** The choices for a drop-down, with the current value kept even when it is not one of the usual ones. */
export function choicesWith(choices, current) {
  return choices.includes(current) ? choices.slice() : [...choices, current].sort((a, b) => a - b);
}

/** The name of a chat from the core's id ("d:<peer>" or "g:<group>"): the chat list knows it, else a short id. */
export function chatName(chatId, chats) {
  const c = (chats || []).find((x) => x.id === chatId);
  if (c && c.name) return c.name;
  const id = String(chatId || '').slice(2);
  return id.length > 10 ? id.slice(0, 8) + '…' : id;
}
