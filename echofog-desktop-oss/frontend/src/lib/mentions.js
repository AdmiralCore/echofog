// Mentions: "@" in the field of a message offers people; what is sent beside the text is their node IDs.

export const MAX_MENTIONS = 50; // one message names at most this many: the core refuses more
export const MAX_ROWS = 8;
export const EVERYBODY = '*';

const WORD = /[\p{L}\p{N}_]/u;
// "@" starts a mention at the start of the text, after a space or after "(": an address has letters before it
const opens = (s, i) => i === 0 || /[\s(]/.test(s[i - 1]);
const ends = (s, i) => i >= s.length || !WORD.test(s[i]);

/** The mention being typed before the cursor: { start (of "@"), query }, or null. */
export function findQuery(text, caret) {
  const m = /(^|[\s(])@([^\s@()]{0,32})$/u.exec(String(text || '').slice(0, caret));
  return m ? { start: caret - m[2].length - 1, query: m[2] } : null;
}

/**
 * The people of a space as the list offers them: show is what the list reads, label is what goes into the text.
 * The label is the name the member gave in the space, else the short ID: a name only I gave stays with me.
 */
export function peopleOf(members, nameOf, short) {
  const others = (members || []).filter((m) => !m.isMe && m.peerId);
  const base = (m) => (m.name || '').trim() || short(m.peerId);
  const count = new Map();
  for (const m of others) count.set(base(m), (count.get(base(m)) || 0) + 1);
  return others.map((m) => {
    const label = count.get(base(m)) > 1 ? `${base(m)} (${short(m.peerId)})` : base(m);
    return { id: m.peerId, show: nameOf(m.peerId) || label, label };
  });
}

/** The rows of the list for the letters typed: at most 8, the names that begin with them first. */
export function matches(people, query, { all = false, limit = MAX_ROWS } = {}) {
  const q = String(query || '').toLowerCase();
  const begins = (p) => p.show.toLowerCase().startsWith(q) || p.label.toLowerCase().startsWith(q);
  const found = (people || []).filter((p) => p.show.toLowerCase().includes(q) || p.label.toLowerCase().includes(q) || p.id.startsWith(q));
  const rows = [...found.filter(begins), ...found.filter((p) => !begins(p))];
  if (all && ('all'.startsWith(q) || 'все'.startsWith(q))) rows.unshift({ id: EVERYBODY, show: '@all', label: 'all' });
  return rows.slice(0, limit);
}

/** Writes "@label " in place of what was typed: { text, caret }. */
export function insert(text, query, caret, label) {
  const head = text.slice(0, query.start) + '@' + label + ' ';
  return { text: head + text.slice(caret), caret: head.length };
}

// the places of "@label" in text, the longer labels first so that a name inside a longer one is not counted
function places(text, labels) {
  const taken = [];
  for (const label of [...labels].sort((a, b) => b.length - a.length)) {
    const at = '@' + label;
    for (let i = text.indexOf(at); i >= 0; i = text.indexOf(at, i + 1)) {
      const end = i + at.length;
      if (opens(text, i) && ends(text, end) && !taken.some((t) => i < t.end && end > t.start)) taken.push({ start: i, end, label });
    }
  }
  return taken.sort((a, b) => a.start - b.start);
}

/** Forgets the picks whose words are gone from the field: the same name typed by hand later names nobody. */
export function prune(text, picked) {
  for (const label of [...picked.keys()]) if (!places(String(text || ''), [label]).length) picked.delete(label);
}

/** Whom the text names of those picked (a Map label -> node ID, or EVERYBODY). */
export function collect(text, picked) {
  const ids = places(String(text || ''), [...picked.keys()]).map((p) => picked.get(p.label));
  return { mentions: [...new Set(ids.filter((i) => i !== EVERYBODY))].slice(0, MAX_MENTIONS), mentionAll: ids.includes(EVERYBODY) };
}

/** Whether one more may be named in this text. */
export function canPick(text, picked, id) {
  if (id === EVERYBODY) return true;
  const { mentions } = collect(text, picked);
  return mentions.includes(id) || mentions.length < MAX_MENTIONS;
}

/** What a key does to an open list of n rows; null leaves the key to the field. */
export function keyAction(key, index, n) {
  if (!n) return null;
  if (key === 'ArrowDown') return { type: 'move', index: (index + 1) % n };
  if (key === 'ArrowUp') return { type: 'move', index: (index - 1 + n) % n };
  if (key === 'Enter' || key === 'Tab') return { type: 'pick' };
  if (key === 'Escape') return { type: 'close' };
  return null;
}

/**
 * Sets off the mentions of a message in its parts (see linkify): { ..., mention: true }. labels are the names this
 * side knows for those named; a name it does not know is set off up to the first space.
 */
export function highlight(parts, msg, labels) {
  const named = !!msg.mentions?.length;
  if (!named && !msg.mentionsAll) return parts;
  const known = [...(labels || []).filter(Boolean), ...(msg.mentionsAll ? ['all'] : [])];
  const out = [];
  for (const p of parts) {
    if (p.href) {
      out.push(p);
      continue;
    }
    const s = p.text;
    const found = places(s, known);
    if (named) {
      for (const m of s.matchAll(/@[^\s@,.!?;:()]+/gu)) {
        const end = m.index + m[0].length;
        if (opens(s, m.index) && !found.some((t) => m.index < t.end && end > t.start)) found.push({ start: m.index, end });
      }
    }
    found.sort((a, b) => a.start - b.start);
    let at = 0;
    for (const f of found) {
      if (f.start > at) out.push({ ...p, text: s.slice(at, f.start) });
      out.push({ ...p, text: s.slice(f.start, f.end), mention: true });
      at = f.end;
    }
    if (at < s.length) out.push({ ...p, text: s.slice(at) });
  }
  return out;
}
