import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, flush } from './ui-harness.mjs';
import { moduleOf, anything } from './hide-stubs.mjs';

// E29-DRAFT-1: what is typed and not sent stays with its chat, for this profile, across a restart of the window.

installDom();
document.createEvent = () => ({ initCustomEvent(type, _b, _c, detail) { this.type = type; this.detail = detail; } });
const clock = fakeClock();
globalThis.setInterval = () => 0; // nothing here waits on a repeating timer

function memStorage() {
  const m = new Map();
  return {
    get length() { return m.size; },
    key: (i) => [...m.keys()][i] ?? null,
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => m.set(k, String(v)),
    removeItem: (k) => m.delete(k),
    keys: () => [...m.keys()].sort(),
    dump: () => JSON.stringify([...m]),
  };
}
globalThis.localStorage = memStorage();
document.hasFocus = () => true;
document.addEventListener = () => {};
document.removeEventListener = () => {};

const { writable, get } = await import('./svelte-store-stub.mjs');
const drafts = await import('../src/lib/stores/drafts.js');
const { forgetLocalTraces } = await import('../src/lib/traces.js');
const tones = await import('../src/lib/tones.js');

const messages = writable([]);
const activeChannel = writable('');
const sent = [];
let sendResult = async () => true;
const calls = [];
const app = new Proxy({}, { get: (_t, name) => async (...a) => { calls.push([name, ...a]); return name === 'ChatList' ? [] : null; } });
let chatEvent;
const conversation = {
  '../stores/drafts.js': drafts,
  '../stores/chats.js': {
    chats: writable([]), messages, activeChannel, thread: writable(null), quotes: writable({}), channels: writable([]),
    mainChannel: writable({}), chatError: writable(''), chatNote: writable(''), activeGroupCalls: writable({}),
    send: async (text, o) => { sent.push([text, o]); return sendResult(); }, fetchQuote: () => {},
    editMessage: async () => true,
  },
  '../tones.js': tones,
  '../i18n/index.js': { t: writable((k) => k), tr: (k) => k, intlLocale: () => 'ru' },
  '../stores/call.store.js': { isCallActive: writable(false), peerInfo: writable({}) },
  '../stores/people.js': { nameOf: writable(() => '') },
  '../stores/panels.js': { panelHidden: writable(() => false), setSelfCard: () => {}, spaceCardOnScreen: () => false },
  '../stores/files.js': { fileError: writable(''), loadTransfers: () => {}, pickAndSend: () => {}, sendPaths: () => {} },
  '../stores/saved.js': { savedError: writable('') },
  '../stores/nav.js': { view: writable('chats') },
};
const { default: Composer } = await import('./fixtures/FakeComposer.svelte');
const fromChats = {
  '../api.js': { App: app, errText: String, on: (name, f) => { if (name === 'group:event') chatEvent = f; return () => {}; } },
  './drafts.js': drafts,
  '../i18n/index.js': conversation['../i18n/index.js'],
};
let stubs = conversation;
globalThis.__stub = (spec) => (spec.endsWith('/Composer.svelte') ? moduleOf(spec, { default: Composer }) : moduleOf(spec, stubs[spec] || {}));
const { default: Conversation } = await import('../src/lib/views/Conversation.svelte');
stubs = fromChats;
const chatsStore = await import('../src/lib/stores/chats.js?stubbed');

const settle = async () => { for (let i = 0; i < 12; i++) await Promise.resolve(); flush(); };
const chat = (id) => ({ id, kind: 'direct', peerId: id.slice(2), name: id, can: { send: true, files: false }, ref: { kind: 'direct', id: id.slice(2) } });
const A = chat('d:aa');
const B = chat('d:bb');
const stored = (p) => globalThis.localStorage.getItem('echofog.drafts.' + p) || '';
let n = 0;
const fresh = () => 'p' + ++n; // a profile of its own for each test

beforeEach(() => { sent.length = 0; sendResult = async () => true; messages.set([]); activeChannel.set(''); });
afterEach(() => { unmountAll(); drafts.useDrafts(''); clock.advance(1000); });

function open(conv) {
  const view = mount(Conversation, { conv });
  const field = () => globalThis.__field;
  const type = async (v) => { field().type(v); await settle(); };
  const go = async (c) => { view.set({ conv: c }); await settle(); };
  return { view, field, type, go };
}
// the window is closed and opened again: only what the storage holds is left
function restart(profile) {
  unmountAll();
  drafts.useDrafts('');
  drafts.useDrafts(profile);
}

test('typed text is saved about half a second later and comes back after another chat and after a restart', async () => {
  const p = fresh();
  drafts.useDrafts(p);
  const w = open(A);
  await w.type('не отправлено');
  clock.advance(drafts.SAVE_MS - 1);
  assert.equal(stored(p), '', 'not on every letter');
  clock.advance(1);
  assert.match(stored(p), /не отправлено/);
  await w.go(B);
  assert.equal(w.field().text(), '');
  await w.type('второй');
  await w.go(A);
  assert.equal(w.field().text(), 'не отправлено');
  clock.advance(drafts.SAVE_MS);
  restart(p);
  assert.equal(open(B).field().text(), 'второй');
});

test('each channel of a space keeps its own draft', async () => {
  const p = fresh();
  drafts.useDrafts(p);
  const w = open({ id: 'g:7', kind: 'group', groupId: '7', name: 'g', can: { send: true }, ref: { kind: 'group', id: '7' } });
  await w.type('в главном');
  activeChannel.set('ch');
  await settle();
  assert.equal(w.field().text(), '');
  await w.type('в канале');
  await w.go(A);
  activeChannel.set('');
  await settle();
  clock.advance(drafts.SAVE_MS);
  const saved = JSON.parse(stored(p));
  assert.equal(saved['g:7'].text, 'в главном');
  assert.equal(saved['g:7/ch'].text, 'в канале');
  assert.equal(saved[A.id], undefined, 'nothing went to the chat opened after');
});

test('a sent message leaves no draft; one that failed stays', async () => {
  const p = fresh();
  drafts.useDrafts(p);
  const w = open(A);
  await w.type('письмо');
  sendResult = async () => false;
  w.field().submit();
  await settle();
  clock.advance(drafts.SAVE_MS);
  assert.match(stored(p), /письмо/);
  sendResult = async () => true;
  w.field().submit();
  await settle();
  clock.advance(drafts.SAVE_MS);
  assert.equal(sent.length, 2);
  assert.equal(w.field().text(), '');
  assert.doesNotMatch(stored(p), /письмо/);
  assert.deepEqual(get(drafts.draftLines), {});
});

test('a send that ends after another chat was opened clears the chat it was sent from, not the one shown', async () => {
  const p = fresh();
  drafts.useDrafts(p);
  let done;
  sendResult = () => new Promise((r) => { done = r; });
  const w = open(A);
  await w.type('из первого');
  w.field().submit();
  await w.go(B);
  await w.type('во втором');
  done(true);
  await settle();
  assert.equal(w.field().text(), 'во втором');
  await w.go(A);
  assert.equal(w.field().text(), '');
});

test('two profiles do not see each other’s drafts', async () => {
  const one = fresh();
  const two = fresh();
  drafts.useDrafts(one);
  await open(A).type('секрет первого');
  restart(two); // switched at once: what was typed must not be lost either
  const w = open(A);
  assert.equal(w.field().text(), '');
  assert.deepEqual(get(drafts.draftLines), {});
  await w.type('слово второго');
  restart(one);
  assert.equal(open(A).field().text(), 'секрет первого');
  assert.match(stored(two), /слово второго/);
  assert.doesNotMatch(stored(two), /секрет/);
  assert.doesNotMatch(stored(one), /слово второго/);
});

test('the answer under way is kept as a reference: no text of the message, no attachment, no path', async () => {
  const p = fresh();
  drafts.useDrafts(p);
  const m = { id: 'm1', sender: 'aa', mine: false, text: 'чужие слова', file: { name: 'x.png', path: 'C:/Users/who/x.png' } };
  drafts.keepDraft(A.id, { text: 'ответ', replyTo: m, editing: null, files: ['C:/secret.bin'] });
  clock.advance(drafts.SAVE_MS);
  assert.match(stored(p), /m1/);
  assert.doesNotMatch(stored(p), /чужие|x\.png|secret|Users/);
  restart(p);
  messages.set([m]);
  const w = open(A);
  await settle();
  assert.equal(w.field().text(), 'ответ');
  assert.equal(w.field().reply().text, 'чужие слова', 'the loaded message is shown');
  w.field().submit();
  await settle();
  assert.equal(sent[0][1].replyTo, 'm1');
});

test('an edit under way is not a draft: it is neither saved nor listed', async () => {
  const p = fresh();
  drafts.useDrafts(p);
  drafts.keepDraft(A.id, { text: 'правка', replyTo: null, editing: { id: 'm', text: 'было' } });
  clock.advance(drafts.SAVE_MS);
  assert.equal(drafts.draftOf(A.id).text, 'правка', 'switching chats keeps it as before');
  assert.doesNotMatch(stored(p), /правка|было/);
  assert.deepEqual(get(drafts.draftLines), {});
});

test('the list has the first letters of a chat’s draft, a channel’s too', () => {
  drafts.useDrafts(fresh());
  drafts.keepDraft('d:aa', { text: '  много\n слов ' + 'я'.repeat(60) });
  drafts.keepDraft('g:1/ch', { text: 'в канале' });
  drafts.keepDraft('g:2#root', { text: 'в ветке' });
  const lines = get(drafts.draftLines);
  assert.equal(lines['d:aa'], 'много слов ' + 'я'.repeat(29) + '…');
  assert.equal(lines['g:1'], 'в канале');
  assert.equal(lines['g:2'], undefined);
});

test('a deleted chat takes its drafts with it, and the window closing it does not bring them back', async () => {
  const p = fresh();
  drafts.useDrafts(p);
  for (const k of ['g:1', 'g:1/ch', 'g:1#r', 'g:10', 'd:aa']) drafts.keepDraft(k, { text: 'т ' + k });
  drafts.dropDrafts('g:1');
  drafts.keepDraft('g:1', { text: 'т g:1' }); // the field that is going away
  clock.advance(drafts.SAVE_MS);
  assert.deepEqual(Object.keys(JSON.parse(stored(p))).sort(), ['d:aa', 'g:10']);
  drafts.reviveDrafts('g:1');
  drafts.keepDraft('g:1', { text: 'снова' });
  assert.equal(drafts.draftOf('g:1').text, 'снова');
});

test('leaving a space, deleting a contact or a request, and being removed clear that chat’s draft only', async () => {
  const p = fresh();
  drafts.useDrafts(p);
  const keys = ['g:left', 'd:gone', 'd:req', 'g:kicked', 'd:stays'];
  for (const k of keys) drafts.keepDraft(k, { text: 'т ' + k });
  await chatsStore.leaveGroup({ id: 'g:left', groupId: 'left' });
  await chatsStore.deleteContact({ id: 'd:gone', peerId: 'gone' });
  await chatsStore.dismissRequest({ id: 'd:req', peerId: 'req' });
  await chatsStore.loadChats();
  await chatEvent({ kind: 'removed', groupId: 'kicked' });
  await settle();
  clock.advance(drafts.SAVE_MS);
  assert.deepEqual(Object.keys(JSON.parse(stored(p))), ['d:stays']);
});

test('deleting a profile removes its drafts and leaves the others', () => {
  const s = globalThis.localStorage;
  const gone = fresh();
  const kept = gone + 'x'; // a name that begins like the removed one
  drafts.useDrafts(kept);
  drafts.keepDraft(A.id, { text: 'остаётся' });
  drafts.useDrafts(gone);
  drafts.keepDraft(A.id, { text: 'уходит' }); // not yet written: it must not be written afterwards
  drafts.forgetDrafts(gone);
  forgetLocalTraces(s, gone);
  clock.advance(drafts.SAVE_MS);
  assert.equal(stored(gone), '');
  assert.match(stored(kept), /остаётся/);
});

test('the window is wired: the list shows the draft, the profile owns it, the thread saves as it is typed', async () => {
  const { readFileSync } = await import('node:fs');
  const src = (f) => readFileSync(new URL('../src/lib/' + f, import.meta.url), 'utf8');
  assert.match(src('views/Chats.svelte'), /\$draftLines\[c\.id\][^]*?chats\.draft/);
  assert.match(src('views/Shell.svelte'), /\$: useDrafts\(\$profile\)/);
  assert.match(src('stores/session.js'), /forgetDrafts\(name\)[^]*?forgetLocalTraces\(undefined, name\)/);
  assert.match(src('views/Conversation.svelte'), /dropDrafts\(conv\.id\)/);
  assert.match(src('features/chat/ChatInfo.svelte'), /dropDrafts\(/);
  assert.match(src('features/chat/ThreadPanel.svelte'), /\$: noteDraft\(text, editing\)/);
  assert.equal((src('i18n/ns/chats.js').match(/'chats\.draft':/g) || []).length, 2);
});
