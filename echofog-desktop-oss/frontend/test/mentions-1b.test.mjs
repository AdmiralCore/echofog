import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { installDom, fakeClock, mount, unmountAll, all, byTag, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';
import { writable, get } from './svelte-store-stub.mjs';

// E29-MENTION-1b, the tail of the acceptance of mentions: names on the screen for "@<short ID>", picks that do not
// linger, and three links that no test held.

installDom();
document.createEvent = () => ({ initCustomEvent(type, _b, _c, detail) { this.type = type; this.detail = detail; } });
fakeClock();
Object.assign(document, { hasFocus: () => true, addEventListener() {}, removeEventListener() {}, visibilityState: 'visible' });
globalThis.setInterval = () => 0;
globalThis.localStorage = { getItem: () => null, setItem() {} };

const id = (c) => c.repeat(64);
const short = (s, n = 6) => (s ? `${s.slice(0, n)}…${s.slice(-n)}` : '');
const mentions = await import('../src/lib/mentions.js');

const meStore = writable({ id: id('e') });
const App = new Proxy({}, { get: () => async () => [] });
const stubs = {
  '../api.js': { App, on: () => () => {}, errText: (e, f) => f },
  '../sounds.js': { play() {} },
  '../services/call.service.js': { callState: writable({ inCall: false }) },
  './call.store.js': { ringIncoming() {}, incomingCall: writable(null), declineIncomingCall() {}, convergeGroupCall() {}, peerInfo() {} },
  '../i18n/index.js': { t: writable((k) => k), tr: (k) => k },
  './files.js': { clearTransfers() {}, onGroupPost() {} },
  './saved.js': { saved: writable(new Set()) },
  './feed.js': { reactionGate: () => true },
  '../look/grouplook.js': { hasLookFile: () => false, withoutLookFiles: (x) => x },
  '../format.js': { short },
  '../mentions.js': mentions,
  './session.js': { me: meStore },
};
const people = writable({ 'g:1': [{ id: id('a'), show: 'Анна', label: 'Анна' }] });
const picks = new Map();
const pickedFor = (k) => (picks.has(k) ? picks : picks.set(k, new Map())).get(k);
const fieldStubs = {
  '../../mentions.js': mentions,
  '../../stores/mentionPeople.js': { mentionPeople: people, pickedFor, loadPeople: () => {} },
  '../../stores/protocol.js': { isV2: writable(true) },
  './context.js': { useChat: () => ({ nameOf: writable(() => '') }) },
  '../../i18n/index.js': { t: writable((k) => k), tr: (k) => k },
  '../../motion.js': { reduced: writable(true), wow: writable(false), DUR: () => 0 },
  '../../tones.js': { TONES: [], outgoing: (text) => ({ text, tone: '' }), toneMetadata: () => '', withTone: (m) => m, drawingCaption: (text) => ({ caption: text, tone: '' }) },
};
globalThis.__stub = (spec) => moduleOf(spec, fieldStubs[spec] || stubs[spec] || {});

const chats = await import('../src/lib/stores/chats.js?stubbed');
const store = await import('../src/lib/stores/mentionPeople.js?stubbed');
const { default: Composer } = await import('../src/lib/features/chat/Composer.svelte');
const settle = async () => { for (let i = 0; i < 8; i++) await Promise.resolve(); flush(); };
afterEach(() => { unmountAll(); picks.clear(); });

function open() {
  const view = mount(Composer, { conv: { id: 'g:1', kind: 'group', groupId: '1', can: {} } });
  const area = byTag(view.target, 'textarea')[0];
  area.focus = () => {};
  area.setSelectionRange = (a) => { area.selectionStart = a; };
  const fire = (name, e = {}) => { for (const f of [...(area.handlers[name] || [])]) f.call(area, { currentTarget: area, target: area, preventDefault() {}, stopPropagation() {}, ...e }); flush(); };
  const type = async (text) => { area.value = text; area.selectionStart = text.length; fire('focus'); fire('input'); await settle(); };
  const key = async (k) => { fire('keydown', { key: k }); await settle(); };
  const rows = () => all(view.target, (e) => e.attrs.role === 'option');
  return { view, area, type, key, rows };
}

test('a message from the core keeps whom it names', () => {
  const m = chats.norm({ id: 'm', author: id('a'), text: 'x', mentions: [id('b')], mentionsAll: true, mentioned: true });
  assert.deepEqual(m.mentions, [id('b')]);
  assert.equal(m.mentionsAll, true);
  assert.equal(m.mentioned, true);
});

test('the chat screens give the field the chat it writes in', () => {
  for (const f of ['views/Conversation.svelte', 'features/chat/ThreadPanel.svelte']) {
    const tag = /<Composer\b[^]*?\/>/.exec(readFileSync(new URL('../src/lib/' + f, import.meta.url), 'utf8'))[0];
    assert.match(tag, /\{conv\}/, f);
  }
});

test('the field names no more than 50: the 51st is refused and said so', async () => {
  const picked = pickedFor('g:1');
  let text = '';
  for (let i = 0; i < mentions.MAX_MENTIONS; i++) {
    picked.set('p' + i, String(i).padStart(64, '0'));
    text += `@p${i} `;
  }
  const { area, type, key, rows, view } = open();
  await type(text + '@Ан');
  assert.equal(rows().length, 1);
  await key('Enter');
  assert.equal(area.value, text + '@Ан', 'nothing is written');
  const shown = (n) => (n.nodeType === 3 ? n.data : n.childNodes.map(shown).join(''));
  assert.match(shown(view.target), /chats.at.limit/);
});

test('a pick is forgotten with its words: the name typed by hand afterwards names nobody', async () => {
  const { area, type, key, view } = open();
  const sent = [];
  view.component.$on('submit', (e) => sent.push(e.detail));
  await type('@Ан');
  await key('Enter');
  assert.equal(area.value, '@Анна ');
  await type('@Анна !');
  await key('Enter');
  assert.deepEqual(sent.at(-1).mentions, [id('a')], 'the name stands: the mention stays');
  // sent, the field is empty and is typed in again, by hand
  await type('@');
  await key('Escape');
  await type('@Анна привет');
  await key('Enter');
  assert.deepEqual(sent.at(-1).mentions, []);
});

test('another profile starts with nothing picked and no lists', () => {
  store.pickedFor('g:1').set('Анна', id('a'));
  store.mentionPeople.set({ 'g:1': [] });
  meStore.set({ id: id('f') });
  assert.equal(store.pickedFor('g:1').size, 0);
  assert.deepEqual(get(store.mentionPeople), {});
});

test('the screen reads "@<short ID>" as the name known here; the text of the message stays', () => {
  const nameOf = (i) => ({ [id('a')]: 'Анна', [id('b')]: short(id('b'), 4), [id('c')]: id('c').slice(0, 8) })[i] || short(i, 4);
  const parts = [id('a'), id('b'), id('c'), id('e')].map((i) => ({ text: '@' + short(i), mention: true }));
  parts.push({ text: ' ' + short(id('a')) });
  const msg = { mentions: [id('a'), id('b'), id('c'), id('e')] };
  const out = store.withNames(parts, msg, nameOf, id('e'), 'Вы').map((p) => p.text);
  assert.deepEqual(out, ['@Анна', '@' + short(id('b')), '@' + short(id('c')), '@Вы', ' ' + short(id('a'))]);
  assert.equal(parts[0].text, '@' + short(id('a')));
  for (const f of ['features/chat/MessageBubble.svelte', 'features/chat/ThreadPanel.svelte']) {
    assert.match(readFileSync(new URL('../src/lib/' + f, import.meta.url), 'utf8'), /withNames\(highlight\(linkify\(/, f);
  }
});

// the architect's rule: a pick is forgotten once sent, on Esc, with its words and with the profile
test('after a message went out its picks are forgotten, even if the same words are pasted back; a failed send keeps them', async () => {
  const { area, type, key, view } = open();
  const sent = [];
  view.component.$on('submit', (e) => sent.push(e.detail));
  await type('@Ан');
  await key('Enter');
  await key('Enter');
  await key('Enter'); // not sent: the draft stays and still names her
  assert.deepEqual(sent.at(-1).mentions, [id('a')]);
  view.component.forgetSent();
  await type('@Анна опять');
  await key('Enter');
  assert.deepEqual(sent.at(-1).mentions, []);
  for (const f of ['views/Conversation.svelte', 'features/chat/ThreadPanel.svelte']) {
    assert.match(readFileSync(new URL('../src/lib/' + f, import.meta.url), 'utf8'), /composer\?\.forgetSent\(\)/, f);
  }
});

test('Esc on the list forgets the pick of the name it stood over; the same person named elsewhere stays', async () => {
  const { area, type, key, view } = open();
  const sent = [];
  view.component.$on('submit', (e) => sent.push(e.detail));
  pickedFor('g:1').set('Анна', id('a'));
  await type('@Анна');
  await key('Escape');
  await key('Enter');
  assert.deepEqual(sent.at(-1).mentions, []);
  pickedFor('g:1').set('Анна', id('a'));
  await type('@Анна и @Анна');
  await key('Escape');
  await key('Enter');
  assert.deepEqual(sent.at(-1).mentions, [id('a')]);
});
