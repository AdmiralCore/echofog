import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { writable, get } from './svelte-store-stub.mjs';
import { parseForward, canForward, forwardTargets } from '../src/lib/forward.js';
import * as labels from '../src/lib/labels.js';

// E29-FORWARD-1: forwarding in the window — the mark of a message (docs/protocol/v2/forward.md), what may be
// forwarded, where to, and the one call of the core.

test('the mark is read only when it is a short plain name', () => {
  assert.equal(parseForward('{"fwd":{"from":"Аня"},"tone":"joy"}'), 'Аня');
  assert.equal(parseForward('{"fwd":{"from":"' + 'я'.repeat(64) + '"}}'), 'я'.repeat(64));
  for (const meta of ['', 'fogcall2:{}', '[1]', 'null', '{}', '{"fwd":"Аня"}', '{"fwd":{"from":7}}', '{"fwd":{"from":""}}',
    '{"fwd":{"from":"a\\nb"}}', '{"fwd":{"from":"' + 'я'.repeat(65) + '"}}']) {
    assert.equal(parseForward(meta), '', meta);
  }
});

test('a deleted, withheld or system message and a move of a game are not offered', () => {
  assert.equal(canForward({ text: 'x', meta: '' }), true);
  assert.equal(canForward({ file: { fid: 'f' }, meta: '' }), true);
  for (const m of [null, { deleted: true }, { withheld: true }, { system: true }, { meta: '{"phone":{}}' }]) {
    assert.equal(canForward(m), false, JSON.stringify(m));
  }
});

const chat = (id, extra = {}) => ({ id, name: id, ref: { kind: 'dm', id }, can: { send: true, files: true }, readOnly: false, ...extra });

test('the targets are the chats one may write to, filtered by name', () => {
  const list = [
    chat('Анна'), chat('Борис', { readOnly: true, can: {} }), chat('Вера', { blocked: true }), chat('Глеб', { closed: true }),
    chat('Дина', { request: true }), chat('Егор', { can: { send: true, files: false } }),
  ];
  assert.deepEqual(forwardTargets(list, false, '').map((c) => c.id), ['Анна', 'Егор']);
  assert.deepEqual(forwardTargets(list, true, '').map((c) => c.id), ['Анна'], 'a file needs the right to send files');
  assert.deepEqual(forwardTargets(list, false, ' ЕГ ').map((c) => c.id), ['Егор']);
});

const calls = [];
let refuse = null;
const App = new Proxy({}, {
  get: (_, name) => (...args) => {
    calls.push([name, ...args]);
    if (name === 'ChatForward' && refuse) return Promise.reject(new Error(refuse));
    return Promise.resolve(name === 'ChatList' || name === 'ChatPins' ? [] : name === 'ChatHistory' ? { messages: [], next: '' } : { id: 'e1' });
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
const store = await import('../src/lib/stores/chats.js?stubbed');

test('forwarding asks the core with the open chat, the message and the chosen chat', async () => {
  store.chats.set([
    { id: 'g:G1', kind: 'group', ref: { kind: 'group', id: 'G1' }, groupId: 'G1' },
    { id: 'd:P2', kind: 'direct', ref: { kind: 'dm', id: 'P2' }, peerId: 'P2' },
  ]);
  store.activeId.set('g:G1');
  store.activeChannel.set('dev');
  calls.length = 0;
  refuse = null;
  const to = get(store.chats)[1];
  assert.equal(await store.forwardMessage('m7', to), '');
  assert.deepEqual(calls.find((c) => c[0] === 'ChatForward'),
    ['ChatForward', { kind: 'group', id: 'G1', channel: 'dev' }, 'm7', { kind: 'dm', id: 'P2' }]);
  refuse = 'app: not allowed';
  assert.equal(await store.forwardMessage('m7', to), 'chats.err.notAllowed');
});

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the menu offers forwarding, the picker is mounted and the bubble names the author', () => {
  assert.match(src('features/chat/MessageMenu.svelte'), /canForward\(m\)/);
  assert.match(src('features/chat/MessageMenu.svelte'), /chats\.forward\b/);
  assert.match(src('views/Conversation.svelte'), /<ForwardPicker/);
  assert.match(src('features/chat/ForwardPicker.svelte'), /forwardTargets\(/);
  assert.match(src('features/chat/MessageBubble.svelte'), /parseForward\(m\.meta\)/);
  assert.match(src('features/chat/MessageBubble.svelte'), /chats\.forwardedFrom/);
});

test('a layer of a drawing, a drawing that is a file and a voice message are not offered', () => {
  const meta = (m) => ({ text: 'x', meta: JSON.stringify(m) });
  assert.equal(canForward(meta({ doodle: { v: 1, layer: 0, strokes: [] }, tone: 'shout' })), true);
  assert.equal(canForward(meta({ tone: 'voice' })), true, 'a word in a value is not a member');
  for (const m of [{ doodle: { v: 1, layer: 1, base: 'a' } }, { doodle: { v: 1, layer: 0, ref: { id: 'a' } } }, { doodle: 'x' },
    { voice: { ms: 1 } }, { phone: {} }]) {
    assert.equal(canForward(meta(m)), false, JSON.stringify(m));
  }
});
