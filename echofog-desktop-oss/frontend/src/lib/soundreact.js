// Sound reactions (the soundreact spec of protocol v2): the pure part. A group keeps a few short sounds, each bound to a
// reaction emoji; when somebody reacts with that emoji a client that has the setting on plays the sound. The reaction
// itself is the ordinary one. Everything here is judged by the receiver: a modified sender can send what it likes, and
// what plays is held to these limits.

export const MAX_BYTES = 48 * 1024;
export const MAX_SECONDS = 2;
export const MAX_SOUNDS = 24;
export const PER_PERSON_MS = 2000;
export const MAX_AT_ONCE = 3;
/** how long a group's set is trusted before it is read again, ms */
export const PACK_TTL_MS = 30000;
/** the decoded length may be a few samples over the file's own length */
const SECONDS_SLACK = 0.005;
/** how many persons the gate remembers: a flood of names must not grow it */
const GATE_PEOPLE = 256;

/** The sound bound to an emoji in a group's set, or null: an emoji with no sound is an ordinary reaction. */
export function soundFor(pack, emoji) {
  if (!Array.isArray(pack) || typeof emoji !== 'string') return null;
  return pack.find((s) => s && s.emoji === emoji) || null;
}

/** Whether a sound may be played: its size and the length of the decoded sound (the player checks again). */
export function soundOk(s) {
  if (!s || typeof s !== 'object') return false;
  const { bytes, seconds } = s;
  if (!Number.isFinite(bytes) || bytes <= 0 || bytes > MAX_BYTES) return false;
  if (!Number.isFinite(seconds) || seconds <= 0 || seconds > MAX_SECONDS + SECONDS_SLACK) return false;
  return true;
}

/**
 * The reactions that are new between two looks at one message: [{ emoji, by }]. No earlier look (the history was
 * just loaded) is nothing new; a reaction that was cleared is not a new one.
 */
export function newReactions(prev, next) {
  if (!Array.isArray(prev) || !Array.isArray(next)) return [];
  const had = new Set();
  for (const r of prev) for (const p of r.by || []) had.add(`${r.emoji}\u0000${p}`);
  const out = [];
  for (const r of next) {
    for (const p of r.by || []) if (!had.has(`${r.emoji}\u0000${p}`)) out.push({ emoji: r.emoji, by: p });
  }
  return out;
}

/**
 * The gate of the player: at most one sound in PER_PERSON_MS from one person and at most MAX_AT_ONCE at once. The time is
 * given by the caller. admit returns a token (truthy) when the sound may play, 0 when it is silent; done frees the place.
 */
export function createGate({ perPerson = PER_PERSON_MS, atOnce = MAX_AT_ONCE } = {}) {
  const last = new Map(); // person -> time of the last admitted sound
  const live = new Map(); // token -> person
  let n = 0;
  return {
    admit(person, now) {
      if (live.size >= atOnce) return 0;
      const at = last.get(person);
      if (at !== undefined && now - at < perPerson) return 0;
      if (!last.has(person) && last.size >= GATE_PEOPLE) {
        for (const [p, t] of last) if (now - t >= perPerson) last.delete(p);
        if (last.size >= GATE_PEOPLE) return 0;
      }
      last.set(person, now);
      const token = ++n;
      live.set(token, person);
      return token;
    },
    done(person, token) {
      if (token !== undefined) { live.delete(token); return; }
      for (const [t, p] of live) if (p === person) { live.delete(t); return; }
    },
    playing: () => live.size,
  };
}

/** Whether a sound may play now: both switches, a window the person can see and hear, and not a muted chat. */
export function mayPlay(s) {
  return !!(s && s.all && s.reactions && s.visible && s.focused && !s.dnd);
}

/**
 * What is wrong with a file a manager chose, in words, or '' when it may be sent: the size, the format (an Ogg file
 * begins with OggS) and the length of the decoded sound. The receivers check all of this again.
 */
export function fileProblem({ bytes, head, seconds }, t) {
  if (!Number.isFinite(bytes) || bytes <= 0 || bytes > MAX_BYTES) return t('soundreact.err.big');
  const magic = head instanceof Uint8Array ? String.fromCharCode(...head.slice(0, 4)) : '';
  if (magic !== 'OggS') return t('soundreact.err.format');
  if (!Number.isFinite(seconds) || seconds <= 0) return t('soundreact.err.format');
  if (seconds > MAX_SECONDS + SECONDS_SLACK) return t('soundreact.err.long');
  return '';
}

/** The text for a refusal of the core when a sound is saved. */
export function saveRefusal(message, t) {
  const m = String(message || '').toLowerCase();
  if (m.includes('bad request') || m.includes('некоррект')) return t('soundreact.err.format');
  if (m.includes('forbidden') || m.includes('нет прав') || m.includes('no right') || m.includes('не разреш')) return t('soundreact.err.rights');
  if (/набор полон|уже 24|already has 24|(set|pack) is full/.test(m)) return t('soundreact.err.full');
  return t('soundreact.err.other');
}
