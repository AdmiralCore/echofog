// Links of EchoFog in a message, as cards (CHAT-LINK-CARDS-1): a group invitation, a person's contact link, a join
// link. The wire does not change: a link is the text of a message, and the reader recognises it. What is known of a
// link is only what it carries: a group's name is read by the core (InviteCard), a contact link has the person's name,
// a join link has none, so a short id stands in its place.
import { fromWebLink, classifyLink, openLinkDialog } from './links.js';

const TRAILING = /[.,;:!?)\]»"'”’>]+$/;

/** A short id to show where a link carries no name: the first 8 characters of a key. */
export const shortId = (key) => String(key || '').slice(0, 8);

function cardOfToken(token) {
  const t = token.replace(TRAILING, '');
  if (!/^(https:\/\/[^\s#]+#\S+|echofog-group:\S+|echofog:\/\/\S+|fogcontact1:\S+|fogroup[12]:\S+)$/i.test(t)) return null;
  const link = classifyLink(fromWebLink(t));
  if (!link) return null;
  if (link.kind === 'device') return { kind: 'device', link: link.text };
  if (link.kind === 'group') return { kind: 'group', link: link.text };
  if (link.kind === 'contact') return { kind: 'contact', link: link.text, name: link.name || '', id: shortId(link.key) };
  if (link.kind === 'join') {
    const q = new URLSearchParams(link.text.slice(link.text.indexOf('?') + 1));
    return { kind: 'join', link: link.text, name: '', id: shortId(q.get('id') || '') };
  }
  return null;
}

const tokens = (text) => String(text || '').split(/\s+/).filter(Boolean);

/** The cards a message's text holds, in order, each link once: [{ kind: 'group' | 'contact' | 'join', link, name, id }]. */
export function linkCards(text) {
  const seen = new Set();
  const out = [];
  for (const w of tokens(text)) {
    const c = cardOfToken(w);
    if (c && !seen.has(c.link)) {
      seen.add(c.link);
      out.push(c);
    }
  }
  return out;
}

/** Whether the text is nothing but links that are cards (so the long strings need not be shown). */
export function onlyLinks(text) {
  const w = tokens(text);
  return w.length > 0 && w.every((x) => cardOfToken(x));
}

/** The text without the long strings the cards stand for: `withGroups` says the group cards are on screen. */
export function withoutCardLinks(text, withGroups = true) {
  const s = String(text || '');
  if (!/echofog|fogroup|fogcontact1|#/i.test(s)) return s;
  let changed = false;
  const lines = s.split('\n').map((line) => {
    const words = line.split(/[ \t]+/).filter((w) => {
      const c = cardOfToken(w);
      const drop = !!c && (withGroups || c.kind !== 'group');
      if (drop) changed = true;
      return !drop;
    });
    return changed ? words.join(' ') : line;
  });
  return changed ? lines.join('\n').replace(/\n{3,}/g, '\n\n').trim() : s;
}

/** The text with each link that is a card replaced by `label(card)`: the line of a chat in the list says what it is. */
export function labelCardLinks(text, label) {
  const s = String(text || '');
  if (!/echofog|fogroup|fogcontact1|#/i.test(s)) return s;
  return s.replace(/\S+/g, (w) => {
    const c = cardOfToken(w);
    return c ? label(c) : w;
  });
}

/** The button of a card: the same window as "Open a link", which asks before anything is done. */
export function openCard(card, open = openLinkDialog) {
  open(card.link);
}
