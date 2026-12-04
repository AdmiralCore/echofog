import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { moduleOf } from './hide-stubs.mjs';
import { resendHow } from '../src/lib/delivery.js';
import ns from '../src/lib/i18n/ns/chats.js';

// K9a, item 4: a message that was given up is sent again as a new one, by the methods the window already has.

globalThis.localStorage = { getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.setInterval = () => 0;

const { writable } = await import('./svelte-store-stub.mjs');
const calls = [];
const app = new Proxy({}, {
  get: (_t, name) => async (...a) => {
    calls.push([name, ...a]);
    if (name === 'ChatList') return [];
    if (name === 'ChatVoiceClip') return { audio: 'T2dnUw==' };
    return {};
  },
});
const stubs = {
  '../api.js': { App: app, errText: String, on: () => () => {} },
  '../i18n/index.js': { t: writable((k) => k), tr: (k) => k, intlLocale: () => 'ru' },
  '../services/call.service.js': { callState: writable({}) },
  '../sounds.js': { play: () => {} },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const chats = await import('../src/lib/stores/chats.js?stubbed');

const ref = { kind: 'direct', id: 'aa' };
chats.chats.set([{ id: 'd:aa', kind: 'direct', peerId: 'aa', name: 'aa', can: {}, ref }]);
chats.activeId.set('d:aa');

const failed = (extra) => ({ id: 'm1', mine: true, failed: true, text: '', meta: '', file: null, mentions: [], mentionsAll: false, replyTo: '', thread: '', ...extra });
const sends = () => calls.filter(([n]) => /^Chat(Send|SendVoice|Forward)$/.test(n));

test('what can be sent again', () => {
  assert.equal(resendHow(failed({ text: 'привет' })), 'text');
  assert.equal(resendHow(failed({ file: { fid: 'f' } })), 'file');
  assert.equal(resendHow(failed({ file: { fid: 'f' } }), true), null, 'the phone cannot send a file again');
  assert.equal(resendHow(failed({ meta: '{"voice":{"dur":1000,"wave":[1,2]}}' })), 'voice');
  assert.equal(resendHow(failed({ text: 'x', meta: '{"phone":{}}' })), null, 'a move of a game is not repeated');
  assert.equal(resendHow(failed({})), null);
  for (const m of [failed({ text: 'x', failed: false }), failed({ text: 'x', mine: false }), failed({ text: 'x', deleted: true }), failed({ text: 'x', withheld: true })]) {
    assert.equal(resendHow(m), null);
  }
});

test('the text of a failed message goes out as a new message, with what it answered', async () => {
  calls.length = 0;
  await chats.sendAgain(failed({ text: 'привет', replyTo: 'r1', meta: '{"tone":"joy"}' }));
  assert.deepEqual(sends(), [['ChatSend', ref, { text: 'привет', replyTo: 'r1', thread: '', metadata: '{"tone":"joy"}', mentions: [], mentionAll: false }]]);
});

test('a file goes out again from the copy on this device', async () => {
  calls.length = 0;
  await chats.sendAgain(failed({ id: 'm2', file: { fid: 'f', name: 'a.txt' } }));
  assert.deepEqual(sends(), [['ChatForward', ref, 'm2', ref]]);
});

test('a voice message goes out again with its clip and its wave', async () => {
  calls.length = 0;
  await chats.sendAgain(failed({ id: 'm3', meta: '{"voice":{"dur":1000,"wave":[1,2,255],"fid":"' + '0'.repeat(32) + '"}}' }));
  assert.deepEqual(sends(), [['ChatSendVoice', ref, { audio: 'T2dnUw==', levels: Buffer.from([1, 2, 255]).toString('base64'), replyTo: '', thread: '' }]]);
});

test('the button is in the bubble of a failed message', () => {
  const bubble = readFileSync(new URL('../src/lib/features/chat/MessageBubble.svelte', import.meta.url), 'utf8');
  assert.match(bubble, /resendHow\(/);
  assert.match(bubble, /sendAgain\(m\)/);
  assert.equal(ns.ru['chats.sendAgain'], 'Отправить снова');
  assert.ok(ns.en['chats.sendAgain']);
});
