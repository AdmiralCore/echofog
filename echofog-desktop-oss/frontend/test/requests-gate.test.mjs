import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { writable, get } from './svelte-store-stub.mjs';
import { waitingRequests } from '../src/lib/requests.js';
import * as labels from '../src/lib/labels.js';

// E29-PRIVACY-GATE-1: "only contacts may write" in the window, and "dismiss all" for message requests.

const row = (id, extra = {}) => ({ id, kind: 'direct', request: false, asks: false, ...extra });

test('the requests waiting for a decision are counted', () => {
  const list = [row('a'), row('b', { request: true, asks: true }), row('c', { request: true }), row('d', { request: true, asks: true, blocked: true })];
  assert.deepEqual(waitingRequests(list, true).map((c) => c.id), ['b'], 'a former contact asks nothing');
  assert.deepEqual(waitingRequests(list, false).map((c) => c.id), ['b', 'c']);
});

const calls = [];
const App = new Proxy({}, {
  get: (_, name) => (...args) => {
    calls.push([name, ...args]);
    return Promise.resolve(name === 'ChatList' || name === 'ChatPins' ? [] : name === 'ChatHistory' ? { messages: [], next: '' } : 2);
  },
});
globalThis.localStorage = globalThis.localStorage || { getItem: () => null, setItem() {} };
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
// reading the list starts the periodic reads of the store: they must not keep the test process alive
const every = globalThis.setInterval;
globalThis.setInterval = (...a) => { const h = every(...a); h.unref?.(); return h; };
const store = await import('../src/lib/stores/chats.js?stubbed');

test('dismissing all asks the core once, leaves an open request and reads the list again', async () => {
  store.chats.set([{ id: 'd:P', kind: 'direct', ref: { kind: 'dm', id: 'P' }, peerId: 'P', request: true, asks: true }]);
  store.activeId.set('d:P');
  calls.length = 0;
  await store.dismissAllRequests();
  assert.equal(calls.filter((c) => c[0] === 'DismissAllMessageRequests').length, 1);
  assert.ok(calls.some((c) => c[0] === 'ChatList'));
  assert.notEqual(get(store.activeId), 'd:P');
});

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the list offers "dismiss all" behind a question, and the choice of contacts only says what a stranger sees', () => {
  assert.match(src('views/Chats.svelte'), /<DismissAllBar/);
  const bar = src('features/chat/DismissAllBar.svelte');
  assert.match(bar, /waitingRequests\(/);
  assert.match(bar, /await ask\(/);
  assert.match(bar, /dismissAllRequests\(/);
  const card = src('components/PrivacyCard.svelte');
  assert.match(card, /privacy\.messages === 'contacts'[\s\S]{0,200}settings\.contactsOnlyHint/);
  const i18n = src('i18n/ns/settings.js');
  assert.equal(i18n.match(/'settings\.contactsOnlyHint'/g).length, 2);
});

test('the hints say who of the shared spaces may still write and that a stranger will not get through by call', () => {
  const card = src('components/PrivacyCard.svelte');
  assert.match(card, /settings\.whoCalls[\s\S]*<\/select>[\s\S]{0,300}privacy\.messages === 'contacts'[\s\S]{0,200}settings\.callsContactsOnlyHint/);
  const i18n = src('i18n/ns/settings.js');
  assert.equal(i18n.match(/'settings\.callsContactsOnlyHint'/g).length, 2);
  assert.match(i18n, /'settings\.contactsOnlyHint': '[^']*общих пространств[^']*из пространств/);
  assert.match(i18n, /'settings\.contactsOnlyHint': '[^']*shared spaces[^']*from spaces/);
});
