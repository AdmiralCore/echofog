// 1082b: the row keeps the stored name beside the shown one, so that a change of the picture does not rename the contact;
// a switch of the language says the rows again. The real store runs here; its imports are stubbed.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { writable, get } from './svelte-store-stub.mjs';
import * as labels from '../src/lib/labels.js';

const UNNAMED = 'Контакт abc123';
const lang = writable('en');
const calls = [];
const App = new Proxy({}, {
  get: (_, name) => async () => {
    calls.push(name);
    return name === 'ChatList' ? [{ ref: { kind: 'dm', id: 'abc123def' }, name: UNNAMED }] : null;
  },
});

globalThis.localStorage = { getItem: () => null, setItem() {} };
globalThis.setInterval = () => 0; // the store's own polls would keep the test process alive
const stubs = {
  '../api.js': { App, on: () => () => {}, errText: String },
  '../sounds.js': { play() {} },
  '../services/call.service.js': { callState: writable({ inCall: false }) },
  './call.store.js': { ringIncoming() {}, incomingCall: writable(null), declineIncomingCall() {}, convergeGroupCall() {}, peerInfo() {} },
  '../i18n/index.js': { tr: (k, p) => (k === 'chats.defaultContact' ? (get(lang) === 'en' ? 'Contact ' : 'Контакт ') + p.id : k), lang },
  '../labels.js': labels,
  './files.js': { clearTransfers() {}, onGroupPost() {} },
  './saved.js': { saved: writable(new Set()) },
  './feed.js': { reactionGate: () => true },
};
globalThis.__stub = (spec) => stubs[spec] || {};
const store = await import('../src/lib/stores/chats.js?stubbed');
const settle = () => new Promise((r) => setTimeout(r, 5));
const row = () => get(store.chats)[0];

test('the row shows the words and keeps the stored name; a switch of the language says it again', async () => {
  await store.loadChats();
  assert.equal(row().name, 'Contact abc123');
  assert.equal(labels.storedName(row()), UNNAMED);
  calls.length = 0;
  lang.set('ru');
  await settle();
  assert.ok(calls.includes('ChatList'), 'the list was not read again');
  assert.equal(row().name, UNNAMED);
});

test('a change of the picture does not change the name', () => {
  const s = readFileSync(new URL('../src/lib/features/chat/ContactProfile.svelte', import.meta.url), 'utf8');
  assert.match(s, /saveProfile\(storedName\(conv\), await squarePicture\(file\)\)/);
  assert.match(s, /saveProfile\(storedName\(conv\), ''\)/);
  assert.doesNotMatch(s, /saveProfile\(conv\.name/);
  assert.equal(labels.storedName({ name: 'Ann' }), 'Ann');
});
