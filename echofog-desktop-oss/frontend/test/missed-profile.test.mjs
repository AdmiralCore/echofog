import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { moduleOf } from './hide-stubs.mjs';
import { deliveryText, resendHow } from '../src/lib/delivery.js';
import ns from '../src/lib/i18n/ns/chats.js';
import common from '../src/lib/i18n/ns/common.js';

// K9a, after the acceptance: the missed calls say who called and when, so they stay in the memory of the window and go
// with the profile, the contact and the session; every place that names a state of a message has its text.

const kept = new Map();
globalThis.localStorage = {
  get length() { return kept.size; },
  key: (i) => [...kept.keys()][i] ?? null,
  getItem: (k) => kept.get(k) ?? null,
  setItem: (k, v) => kept.set(k, String(v)),
  removeItem: (k) => kept.delete(k),
};
globalThis.setInterval = () => 0;

const { writable, get } = await import('./svelte-store-stub.mjs');
const events = {};
const app = new Proxy({}, { get: (_t, name) => async () => (name === 'ChatList' || name === 'GetProfiles' ? [] : {}) });
const incomingCall = writable(null);
let declined = 0;
const stubs = {
  '../api.js': { App: app, errText: String, waitForBridge: async () => {}, on: (name, f) => { events[name] = f; return () => {}; } },
  '../i18n/index.js': { t: writable((k) => k), tr: (k) => k, intlLocale: () => 'ru' },
  '../services/call.service.js': { callState: writable({}) },
  './call.store.js': { incomingCall, declineIncomingCall: () => { declined++; incomingCall.set(null); }, ringIncoming: () => {}, peerInfo: writable({}) },
  '../sounds.js': { play: () => {} },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const chats = await import('../src/lib/stores/chats.js?stubbed');
const session = await import('../src/lib/stores/session.js?stubbed');
const { missedBook } = await import('../src/lib/stores/missed.js');
await chats.loadChats(); // the window listens from here on

const missed = (from, callId) => events['call:missed']({ from, callId, timestamp: 1000 });
const conv = { id: 'd:aa', kind: 'direct', peerId: 'aa' };

beforeEach(() => { missedBook.set({}); declined = 0; });

test('nothing of a missed call is put in the page storage', () => {
  missed('aa', 'c1');
  assert.ok(get(missedBook).aa);
  assert.equal([...kept].some(([k, v]) => /missed/.test(k) || v.includes('c1')), false);
});

test('the missed calls go with the session and the profile', async () => {
  for (const leave of [() => chats.closeChats(), () => session.lock(), () => session.logout(), () => session.lockedByApp(), () => session.removeProfile('p', 'x')]) {
    missed('aa', 'c1');
    await leave();
    assert.deepEqual(get(missedBook), {}, String(leave));
  }
});

test('the missed calls of a contact go with the contact', async () => {
  for (const gone of [chats.deleteContact, chats.blockPeer, chats.blockRequest, chats.dismissRequest]) {
    missedBook.set({});
    missed('aa', 'c1');
    missed('bb', 'c2');
    await gone(conv);
    assert.deepEqual(Object.keys(get(missedBook)), ['bb'], gone.name);
  }
});

test('a call that was taken back stops ringing, another one goes on', () => {
  incomingCall.set({ callId: 'c9' });
  missed('aa', 'c1');
  assert.equal(declined, 0);
  missed('aa', 'c9');
  assert.equal(declined, 1);
});

test('the reason that comes with a state reaches the message', () => {
  chats.messages.set([{ id: 'm1', mine: true, state: 'relayed', pending: true, reason: '' }]);
  events['message:state']({ id: 'm1', state: 'expired', reason: 'the recipient refused it' });
  const m = get(chats.messages)[0];
  assert.equal(m.failed, true);
  assert.equal(deliveryText((k, p) => ns.ru[k].replace('{why}', p?.why), 'notSent', m.reason), 'Ошибка: собеседник не принимает письмо');
});

test('every state has its words wherever it is named', () => {
  for (const lang of ['ru', 'en']) {
    const tt = (k, p) => (ns[lang][k] ?? common[lang][k] ?? 'MISSING ' + k).replace(/\{(\w+)\}/g, (all, n) => p?.[n] ?? all);
    for (const state of ['waiting', 'keys', 'offline', 'noroute', 'relayed', 'sent', 'delivered', 'read', 'stale', 'notSent']) {
      for (const field of ['key', 'note']) assert.doesNotMatch(deliveryText(tt, state, '', field), /MISSING|\{/, lang + ' ' + state + ' ' + field);
    }
  }
  for (const f of ['MessageBubble', 'MessageMenu', 'ThreadPanel']) {
    const src = readFileSync(new URL('../src/lib/features/chat/' + f + '.svelte', import.meta.url), 'utf8');
    assert.match(src, /deliveryText\(/, f);
    assert.doesNotMatch(src, /'chats\.(st|note)\.' \+/, f);
  }
});

test('an album of a group is not sent again by its caption alone', () => {
  const m = { mine: true, failed: true, text: 'подпись', meta: '', file: null };
  assert.equal(resendHow({ ...m, album: { direct: false } }), null);
  assert.equal(resendHow({ ...m, album: { direct: true } }), 'text');
});
