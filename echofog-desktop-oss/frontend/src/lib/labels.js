// The labels the core writes itself into the journal and the contacts, in Russian: the window says them in its own
// language when it shows them. What is stored stays as it is.
import { dmTag } from './album.js';

// internal/v2/app/contacts.go, defaultAlias
const UNNAMED = /^Контакт ([0-9A-Za-z]{6})$/;

/** The name of a contact as shown: the name a person gave, or the words for one nobody has named yet. */
export function contactName(name, tr) {
  const m = UNNAMED.exec(name || '');
  return m ? tr('chats.defaultContact', { id: m[1] }) : name || '';
}

/** The name of a chat as the core has it: what is given back to the core, never the words shown for it. */
export const storedName = (chat) => chat.rawName || chat.name;

/** The line of an album message without a caption, '' for any other message (internal/v2/app/album.go). */
export function albumLabel(m, tr) {
  const album = !m.deleted && !m.edited && dmTag(m.meta);
  return album && album.nocap ? tr('chats.album.title', { n: album.fids.length }) : '';
}
