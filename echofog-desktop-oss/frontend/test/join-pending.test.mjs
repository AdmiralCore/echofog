import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { writable, get } from './svelte-store-stub.mjs';
import * as labels from '../src/lib/labels.js';

// JOIN-PENDING-UI-1: a member who is not let in yet has no history and no pins on the core, which answers
// "Такого чата нет". The store must not ask for them while the chat waits, so the open chat shows the waiting
// banner and no red error. The real store runs here; its imports are stubbed (see hooks.mjs, `?stubbed`).

const CORE_NO_CHAT = 'Такого чата нет';
const calls = [];
const App = new Proxy({}, {
  get: (_, name) => (...args) => {
    calls.push(name);
    if (name === 'ChatHistory' || name === 'ChatPins') return Promise.reject(new Error(CORE_NO_CHAT));
    return Promise.resolve(name === 'ChatList' ? [] : null);
  },
});

globalThis.localStorage = { getItem: () => null, setItem() {} };
const stubs = {
  '../api.js': { App, on: () => () => {}, errText: (err, fallback) => (err && err.message) || fallback },
  '../sounds.js': { play() {} },
  '../services/call.service.js': { callState: writable({ inCall: false }) },
  './call.store.js': { ringIncoming() {}, incomingCall: writable(null), declineIncomingCall() {}, convergeGroupCall() {}, peerInfo() {} },
  '../i18n/index.js': { tr: (k) => k, lang: writable('ru') },
  '../labels.js': labels,
  './files.js': { clearTransfers() {}, onGroupPost() {} },
  './saved.js': { saved: writable(new Set()) },
  './feed.js': { reactionGate: () => true },
};
globalThis.__stub = (spec) => stubs[spec] || {};
const store = await import('../src/lib/stores/chats.js?stubbed');

const settle = () => new Promise((r) => setTimeout(r, 5));

function group(pending) {
  return {
    id: 'g:G1', kind: 'group', groupKind: 'group', ref: { kind: 'group', id: 'G1' }, groupId: 'G1', peerId: '', pubKey: '',
    name: 'Group', online: true, blocked: false, request: false, myRole: '', members: 3, avatar: '',
    can: {}, readOnly: true, last: '', lastId: '', ts: 0, unread: 0, upgraded: true, requests: 0, pending,
  };
}

function reset(pending) {
  calls.length = 0;
  store.activeId.set('');
  store.chatError.set('');
  store.chats.set([group(pending)]);
}

test('waiting to be let in: opening the chat asks the core for no history and no pins', async () => {
  reset('admission');
  await store.openChat('g:G1');
  await settle();
  assert.ok(!calls.includes('ChatHistory'), 'the history is not asked for a chat that waits');
  assert.ok(!calls.includes('ChatPins'), 'the pins are not asked for a chat that waits');
  assert.equal(get(store.chatError), '', 'no red error is shown for the waiting chat');
});

test('the member chat: opening it does ask for the history and the pins', async () => {
  reset('');
  await store.openChat('g:G1');
  await settle();
  assert.ok(calls.includes('ChatHistory'), 'a chat we are in loads its history');
  assert.ok(calls.includes('ChatPins'), 'a chat we are in loads its pins');
});

// the "you" card at the foot of the column: its connection line is cut with an ellipsis, so it is shown in full
// on hover (title) and wraps onto a second line instead of being cut.
test('the connection line at the foot of the profile is shown in full', () => {
  const card = readFileSync(new URL('../src/lib/features/chat/SelfCard.svelte', import.meta.url), 'utf8');
  assert.match(card, /<span class="sc-net" title=\{netText\(\$netStatus, \$t\)\}>\{netText\(\$netStatus, \$t\)\}<\/span>/,
    'the line carries its full text as the hover title');
  assert.match(card, /\.sc-who span\.sc-net\s*\{[^}]*white-space:\s*normal/, 'the line wraps instead of an ellipsis');
});
