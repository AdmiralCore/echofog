import { writable } from 'svelte/store';
import { parseContactInput, parseRelayLink } from './contact.js';

// Every kind of EchoFog link the app understands, so that one "open link" dialog takes any of them
// (pasted, scanned, or clicked in a browser, which starts the app with it):
//   echofog://join?…            a node: public (an address) or hidden (it carries an access secret)
//   echofog://relay/host:port/id  a node by its address (a relay, an exit, a node to enter through)
//   host:port/<peer id>          the same without the prefix
//   fogcontact1:… or a 64-hex key  a person to add as a contact
//   echofog-group:2:… and :3:…  an invitation to a group (the core's own forms; :3 is that of a
//                                 maker without a listener, and has no https form)
//   fogroup1:… / fogroup2:…      an invitation to a group of v1 (still understood)
//
// One group invitation comes in several shapes: the core's echofog-group:2:…, the short
// echofog://group/… and the https page …/join/#group/… (also written …/#g/…). All of them are the
// same link, and the app hands people the https one: messengers make it tappable.
export const WEB_LINK_BASE = 'https://admiralcore.github.io/echofog/join/#';

/** The longest link the app takes (a v2 card link with its secret fits); the core has the same limit. */
export const MAX_LINK = 16 * 1024;

/** The longest group invitation: the core refuses a longer one (maxInviteLink). */
export const MAX_GROUP_LINK = 4 * 1024;

/** The core's own form of a group invitation. */
export const GROUP_LINK = 'echofog-group:2:';

// either of the core's forms; the version is kept as it came
const OWN_GROUP = /^echofog-group:[23]:/i;
// any shape of a group invitation as read, whole or damaged
const ANY_GROUP = /^(echofog-group:[23]:|fogroup[12]:|echofog:\/\/(?:group|g)\/)/i;

// an EchoFog link somewhere in a text (a messenger adds words around it, or a dot after it)
const FIND = /(https:\/\/[^\s#]+#\S+|echofog-group:\S+|echofog:\/\/\S+|fogcontact1:\S+|fogroup[12]:\S+)/i;

// A terminal wraps a long line, so a link copied from it carries the breaks inside: the text then
// begins with the whole link, which is joined back before it is looked for.
const JOIN_START = /^(?:echofog:\/\/join\/?\?|echofog-group:[23]:|https:\/\/[^\s#]+\/(?:join\/#join\/?\?|join\/#group\/|#g\/))/i;
const WHITESPACE = /[ \t\r\n]+/g;

function joinWrapped(text) {
  // a break after every character doubles the text at most (with CRLF it is three times; a real
  // link is far shorter than this bound): anything longer cannot be one link
  if (text.length > 2 * MAX_LINK || !JOIN_START.test(text)) return text;
  return text.replace(WHITESPACE, '');
}

/** Whether the data of a group invitation is whole: base64url of the signed invitation JSON. */
function groupDataOK(data) {
  if (typeof data !== 'string' || data.length < 8 || !/^[A-Za-z0-9_-]+$/.test(data)) return false;
  if (typeof atob !== 'function') return true; // the shape is all this build can check
  let json;
  try {
    const b64 = data.replace(/-/g, '+').replace(/_/g, '/');
    const pad = b64.length % 4 ? '='.repeat(4 - (b64.length % 4)) : '';
    json = atob(b64 + pad);
  } catch (_) {
    return false;
  }
  try {
    const p = JSON.parse(json);
    return !!p && typeof p === 'object' && !Array.isArray(p) && !!p.g;
  } catch (_) {
    return false;
  }
}

// marks the data of a :3 invitation in the web form (the core's groupWeb3); the data of a :2 one begins "eyJ"
const WEB_V3 = 'v3_';

/** The app's own form of a group invitation from the data of its web form. */
const groupLink = (data) => (data.startsWith(WEB_V3) ? 'echofog-group:3:' + data.slice(WEB_V3.length) : GROUP_LINK + data);

/**
 * The EchoFog link a text holds, in the app's own form: echofog://join… and echofog://relay/…,
 * fogcontact1:… for a contact, echofog-group:2:… for a group (the v1 fogroup1:/fogroup2:… stay as
 * they are). A group invitation comes as echofog://group/… and as the https page …/join/#group/…
 * (also …/#g/…): both are turned into echofog-group:2:…, or :3:… when the data is marked v3_. It takes the https form from any page (a
 * fork has its own), a link that was percent-encoded on the way, a link with words around it, and
 * the line breaks a terminal put into a pasted link. Other text comes back as it is.
 */
export function fromWebLink(text) {
  const raw = joinWrapped((text || '').trim());
  const found = FIND.exec(raw);
  if (!found) return text;
  let t = found[1].replace(/[.,;:!?)\]»"'”’>]+$/, '');
  const web = /^https:\/\/[^#\s]+#(.+)$/i.exec(t);
  if (web) {
    let frag = web[1];
    if (/^(echofog|echofog-group|fogroup[12]|fogcontact1)%3A/i.test(frag)) {
      try { frag = decodeURIComponent(frag); } catch (_) { /* as it is */ }
    }
    if (/^(echofog:\/\/|echofog-group:[23]:|fogroup[12]:|fogcontact1:)/i.test(frag)) t = frag;
    else if (/^(group|g)\//i.test(frag)) t = groupLink(frag.replace(/^(group|g)\//i, ''));
    else if (/^(join\/?\?|relay\/|contact\/|link\/)/i.test(frag)) t = 'echofog://' + frag;
    else return text;
  }
  // a browser or the OS may hand the app echofog://join/?… (a "/" before the "?"): the same link
  t = t.replace(/^(echofog:\/\/join)\/\?/i, '$1?');
  const app = /^echofog:\/\/(group|g|contact)\/([A-Za-z0-9_-]+)\/?$/i.exec(t);
  if (app) return app[1].toLowerCase() === 'contact' ? 'fogcontact1:' + app[2] : groupLink(app[2]);
  return t;
}

/** The https form of a link to hand people (a page that opens the app): '' for other text. */
export function webLinkOf(link) {
  const t = fromWebLink((link || '').trim()).trim();
  let m;
  if ((m = /^echofog-group:2:([A-Za-z0-9_-]+)$/.exec(t)) || (m = /^fogroup2:([A-Za-z0-9_-]+)$/.exec(t))) return WEB_LINK_BASE + 'group/' + m[1];
  if ((m = /^echofog-group:3:([A-Za-z0-9_-]+)$/.exec(t))) return WEB_LINK_BASE + 'group/' + WEB_V3 + m[1];
  if ((m = /^fogcontact1:([A-Za-z0-9_-]+)$/.exec(t))) return WEB_LINK_BASE + 'contact/' + m[1];
  if ((m = /^echofog:\/\/(.+)$/i.exec(t))) return WEB_LINK_BASE + m[1];
  return '';
}

/** What a pasted text is: { kind: 'join' | 'node' | 'entry' | 'contact' | 'group', … } or null. */
export function classifyLink(text) {
  text = fromWebLink((text || '').trim()).trim();
  if (!text) return null;
  // an invitation to link a device is only warned about: it is taken in the devices card alone (LINK-PHISH-1)
  if (/^echofog:\/\/link\b/i.test(text)) return { kind: 'device', text };
  if (text.length > MAX_LINK) return null;
  if (/^echofog:\/\/join\?/i.test(text)) return { kind: 'join', text };
  const group = /^echofog-group:[23]:(.*)$/i.exec(text);
  if (group) return groupDataOK(group[1]) && text.length <= MAX_GROUP_LINK ? { kind: 'group', text } : null;
  if (/^fogroup[12]:/i.test(text)) return { kind: 'group', text };
  // one line of the entry-node list (Settings > Network > Entry nodes): the core checks the rest
  if (/^(noise3|reality2-quic|reality2-tcp):\/\/\S+$/i.test(text)) return { kind: 'entry', text };
  const node = parseRelayLink(text);
  if (node) return { kind: 'node', text, peerId: node.peerId, addr: node.addr };
  const c = parseContactInput(text);
  if (c) return { kind: 'contact', text, key: c.key, name: c.name };
  return null;
}

/**
 * Which card "Open a link" draws for a classified link, given what the core read from a join link
 * (null until it answers) and whether it runs protocol 2:
 *   'reading'  a join link not read yet
 *   'person'   protocol 2: somebody's contact link, added by the link itself
 *   'old'      protocol 2: a v1 contact link or a bare key, which cannot be added
 *   'contact'  protocol 1: a person, added by the key
 *   'hidden'   an invitation to a hidden node (protocol 2: of a server)
 *   'server' | 'node'  a node to enter through or to use
 *   'entry' | 'group'  as classified; '' for no link
 * On protocol 2 whose link it is follows the role in its card, not whether it carries a secret: the
 * standing contact link of a node behind NAT carries one too.
 */
export function linkCard(link, invite, v2) {
  if (!link) return '';
  if (link.kind === 'contact') return v2 ? 'old' : 'contact';
  if (link.kind === 'node') return 'server';
  if (link.kind !== 'join') return link.kind;
  if (!invite) return 'reading';
  if (v2 && !invite.server) return 'person';
  if (invite.private) return 'hidden';
  return invite.server ? 'server' : 'node';
}

/**
 * What the "new contact" box holds: { key, name } to add, or { error } with the key of a text.
 * Protocol 1 takes a contact link or a 64-character key. Protocol 2 adds a contact by its EchoFog
 * link only (a key does not say where the node is); `key` is then the link as read.
 */
export function readContactBox(text, v2) {
  if (!v2) return parseContactInput(text) || { error: 'chats.err.notContact' };
  const link = classifyLink(text);
  if (link?.kind === 'device') return { error: 'links.deviceWarn' };
  if (link?.kind === 'join') return { key: link.text, name: '' };
  // a v1 contact link in any of its shapes, or a bare key
  return { error: link?.kind === 'contact' ? 'chats.err.keyNeedsLink' : 'chats.err.needLink' };
}

/** Whether the text looks like a link worth offering to open; a bare 64-hex key counts too (the dialog
 * offers to add the contact, and the person confirms the action). */
export const looksLikeLink = (text) => {
  const t = (text || '').trim();
  if (!t || t.length >= 64 * 1024) return false;
  if (classifyLink(t)) return true;
  // a damaged or too long group link still opens the dialog, whose text says what is wrong with it
  const l = fromWebLink(t).trim();
  if (l.length < 64 * 1024 && ANY_GROUP.test(l)) return true;
  // so does a damaged relay, contact or join link (a whole one was taken above): pasting it must
  // not do nothing, the dialog says which characters are missing
  if (l.length <= MAX_LINK && /^(echofog:\/\/|fogcontact1:)/i.test(l)) return true;
  return /^https:\/\/[^\s#]+\/(?:join\/#group\/|#g\/)/i.test(t);
};

/**
 * What is wrong with a text that is not a link: '' when it is one (or empty), else
 * 'damaged' (an EchoFog link with characters missing), 'long' (above the limit), 'foreign' (a link
 * of another app) or 'unknown' (not a link at all).
 */
export function linkProblem(text) {
  const raw = String(text || '').trim();
  if (!raw) return '';
  if (classifyLink(raw)) return '';
  const l = fromWebLink(raw).trim();
  if (ANY_GROUP.test(l)
      || /^https:\/\/[^\s#]+\/(?:join\/#group\/|#g\/)/i.test(raw)) {
    return l.length > MAX_GROUP_LINK || raw.length > MAX_GROUP_LINK ? 'long' : 'damaged';
  }
  if (l.length > MAX_LINK) return 'long';
  if (/^(echofog:|fogcontact1:|fogroup[12]:)/i.test(l)) return 'damaged';
  if (/^https:\/\/[^\s#]+\/join\//i.test(raw)) return 'damaged'; // the join page with a bad fragment
  if (/^[a-z][a-z0-9+.-]*:/i.test(raw) || /^https?:\/\//i.test(raw)) return 'foreign';
  return 'unknown';
}

/** The open-link dialog: null when closed, else { text } (the text may be empty). */
export const openLink = writable(null);

// file: a group file (.fogzip) to open, already chosen (one received in a chat)
export const openLinkDialog = (text = '', file = '') => openLink.set({ text, file });

/** The first group invitation in a message's text, in the app's own form (echofog-group:2:… or :3:…); '' none. */
export function findGroupLink(text) {
  const s = String(text || '');
  if (!/echofog-group|fogroup|group\/|group%2F|#g\//i.test(s)) return '';
  for (const w of s.split(/\s+/)) {
    const m = FIND.exec(w);
    if (!m) continue;
    const t = fromWebLink(m[1].replace(/[.,;:!?)\]»"']+$/, ''));
    if (OWN_GROUP.test(t) || /^fogroup[12]:/i.test(t)) return t;
  }
  return '';
}

/**
 * Which version an echofog://join link is and whether it carries a secret (an invitation):
 * { version, hasSecret }, or null when the text is not a join link. Version 1 has no "v"; "v=2" is
 * the card link of protocol 2; a "v" that is not a number gives 0. The secret itself is never
 * returned, so the result is safe to show or log.
 */
export function joinInfo(text) {
  if (typeof text !== 'string') return null;
  const t = fromWebLink(text.trim()).trim();
  if (!t || t.length > MAX_LINK) return null;
  const m = /^echofog:\/\/join\?(.*)$/is.exec(t);
  if (!m) return null;
  const q = new URLSearchParams(m[1]);
  const v = q.get('v');
  const version = v === null ? 1 : /^\d{1,3}$/.test(v) ? Number(v) : 0;
  return { version, hasSecret: q.has('s') || q.has('token') };
}

/** Whether a text is a group invitation and nothing else. */
export const onlyGroupLink = (text) => /^\S+$/.test(String(text || '').trim()) && !!findGroupLink(text);
