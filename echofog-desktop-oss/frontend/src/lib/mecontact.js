// The "Me" screen's link (ME-LINK-UI-1): protocol 2 shows the permanent join link the core gives;
// protocol 1 keeps the contact link made from the key. While the core has not said which protocol
// it runs there is no link at all: a v1 link must never stand in for a v2 one (CONTACT-LINK-ANY-1).
import { makeContactLink } from './contact.js';

/** How often the "Me" screen asks again while the core has no link yet. */
export const LINK_RETRY_MS = 5000;

/** The link to show and copy on the "Me" screen: '' when there is none yet. */
export function meLinkOf({ known, v2, pubKey, name, v2Link }) {
  if (!known) return '';
  if (v2) return v2Link?.link || '';
  return pubKey ? makeContactLink(name, pubKey) : '';
}

/** The i18n key of what to say when the core gives no link, or '' to show the core's own text. The
 *  "not built" text of a build without protocol 2 never reaches the person. */
export function linkErrorKey(msg) {
  const s = String(msg || '');
  if (/появится после подключения|will appear after connecting/.test(s)) return 'chats.linkWaiting';
  if (/ещё не собран/.test(s)) return 'chats.linkFailed';
  return '';
}
