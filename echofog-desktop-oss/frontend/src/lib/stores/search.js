// Search through the core (CHAT-SEARCH-1). The core looks through the whole log of a chat, not only the part that
// is loaded; the query goes there and nowhere else (it is not saved).

import { App } from '../api.js';
import { norm } from './chats.js';
import { searchWanted } from '../searchhit.js';

export { searchWanted, hitTarget, snippetParts } from '../searchhit.js';

/**
 * Looks for query in one chat (ref) or in every chat (null). Hits come newest first; `next` asks for the following
 * page ('' at the end).
 */
export async function searchChats(ref, query, cursor = '', limit = 30) {
  if (!searchWanted(query)) return { hits: [], next: '' };
  const page = await App.ChatSearch(ref || { kind: '', id: '' }, query, cursor, limit);
  return {
    next: page.next || '',
    hits: (page.hits || []).map((h) => ({ ref: h.ref, msg: norm(h.message), snippet: h.snippet || '', marks: h.marks || [] })),
  };
}
