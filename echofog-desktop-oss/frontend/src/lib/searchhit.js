// The pure parts of the search through the core (CHAT-SEARCH-1); see stores/search.js.

/** Whether the query has a word in it (letters or digits): nothing else is worth asking. */
export const searchWanted = (q) => /[\p{L}\p{N}_]/u.test(q || '');

/** The chat id of the list and the channel a hit is in. */
export function hitTarget(hit) {
  const r = hit.ref;
  return { chatId: (r.kind === 'group' ? 'g:' : 'd:') + r.id, channel: r.channel || '' };
}

/** Cuts a snippet into pieces that are marked or not; marks are character ranges (not bytes). */
export function snippetParts(text, marks) {
  const chars = Array.from(text || '');
  const out = [];
  let at = 0;
  for (const [from, to] of marks || []) {
    if (from < at || to > chars.length || to <= from) continue;
    if (from > at) out.push({ text: chars.slice(at, from).join(''), hit: false });
    out.push({ text: chars.slice(from, to).join(''), hit: true });
    at = to;
  }
  if (at < chars.length) out.push({ text: chars.slice(at).join(''), hit: false });
  return out;
}
