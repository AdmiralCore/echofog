import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { installDom, fakeClock, mount, unmountAll, all, byTag, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';
import * as platform from '../src/lib/platform.js';
import * as rules from '../src/lib/forward.js';
import settings from '../src/lib/i18n/ns/settings.js';
import * as labels from '../src/lib/labels.js';

// E19-PHONE-E29-1: forwarding, who may write, drafts on the phone.

installDom();
fakeClock();
const { writable } = await import('./svelte-store-stub.mjs');
// the card sets the chosen option of a select: the fake DOM has to list them
Object.defineProperty(Object.getPrototypeOf(document.createElement('select')), 'options', {
  configurable: true,
  get() { return byTag(this, 'option'); },
});

const mobileDir = new URL('../../../echofog-core-oss/mobile/', import.meta.url);
const phoneNames = new Set(readdirSync(mobileDir).filter((f) => /^screens.*\.go$/.test(f) && !f.endsWith('_test.go'))
  .flatMap((f) => [...readFileSync(new URL(f, mobileDir), 'utf8').matchAll(/"([A-Z]\w*)"\s*:/g)].map((m) => m[1])));

test('the phone answers forwarding, drafts and who may write', () => {
  const lacking = new Set(Object.values(platform.NAMES_NOT_ON_PHONE).flat());
  for (const n of ['ChatForward', 'ChatDraftPut', 'ChatDrafts', 'GetPrivacy', 'SetPrivacy', 'GetBlockedPeers']) {
    assert.ok(phoneNames.has(n), n + ' is not on the list of the phone');
    assert.ok(!lacking.has(n), n + ' is still written down as lacking');
  }
});

const calls = [];
const phone = {
  GetPrivacy: async () => ({ messages: 'everyone', calls: 'contacts' }),
  SetPrivacy: async () => {},
  GetBlockedPeers: async () => [{ peer_id: 'ab'.repeat(32), alias: 'Кто-то', at: 0 }],
  GetReadReceipts: async () => true,
};
let backend = phone;
const App = new Proxy({}, { get: (_, k) => async (...a) => {
  calls.push([k, ...a]);
  if (!backend[k]) throw new Error('not available on Android yet');
  return backend[k](...a);
} });
globalThis.__stub = (spec) => moduleOf(spec, {
  '../api.js': { App, errText: (e) => e.message },
  '../platform.js': platform,
  '../format.js': { short: (s) => s.slice(0, 6), when: String },
  '../stores/chats.js': { loadChats: async () => {} },
  '../stores/protocol.js': { isV2: writable(true) },
  '../i18n/index.js': { t: writable((k) => k), lang: writable('ru') },
  '../labels.js': labels,
}[spec] || {});

const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve(); flush(); };
const text = (n) => (n.nodeType === 3 ? n.data : n.childNodes.map(text).join(''));
afterEach(() => { unmountAll(); calls.length = 0; backend = phone; delete window.__efandroid; });

async function card() {
  const { default: Card } = await import('../src/lib/components/PrivacyCard.svelte');
  const m = mount(Card);
  await settle();
  return m.target;
}

test('on the phone the card shows who may write and the blocked people, and nothing about calls it cannot take', async () => {
  window.__efandroid = true;
  const target = await card();
  const selects = byTag(target, 'select');
  assert.equal(selects.length, 1, 'only who may write');
  assert.match(text(target), /settings\.whoMessages/);
  // the hint does not promise a choice about calls
  assert.match(text(target), /settings\.privacyHintMessages/);
  assert.doesNotMatch(text(target), /settings\.whoCalls|settings\.groupCallsNote|not available/);
  assert.match(text(target), /settings\.blocked[\s\S]*Кто-то/);
  // a name the phone lacks takes its own switch away, not the whole section
  assert.doesNotMatch(text(target), /settings\.allowFromSpaces/);
  for (const f of selects[0].handlers.change) f({ currentTarget: { value: 'contacts' }, target: selects[0] });
  await settle();
  assert.deepEqual(calls.filter((c) => c[0] === 'SetPrivacy'), [['SetPrivacy', { messages: 'contacts', calls: 'contacts' }]]);
  assert.match(text(target), /settings\.contactsOnlyHint/);
  assert.doesNotMatch(text(target), /settings\.callsContactsOnlyHint/);
});

test('on a computer the card keeps calls and the switch of the shared spaces', async () => {
  backend = { ...phone, AllowContactFromSpaces: async () => false };
  const target = await card();
  assert.equal(byTag(target, 'select').length, 2);
  assert.match(text(target), /settings\.whoCalls[\s\S]*settings\.allowFromSpaces/);
});

test('a message with a file is not offered for forwarding on a phone that holds no files', () => {
  const file = { id: 'm', file: { fid: 'f' }, meta: '' };
  const plain = { id: 't', file: null, meta: '' };
  assert.ok(rules.canForward(file) && rules.canForward(plain));
  window.__efandroid = true;
  assert.ok(rules.canForward(plain));
  assert.ok(!rules.canForward(file));
});

// on the 360 px emulator the chosen option was cut in the middle of a word: a native select does not wrap
test('the choices of who may write are short enough for a narrow screen', () => {
  for (const lang of ['en', 'ru']) {
    for (const key of ['settings.who.everyoneRequests', 'settings.who.contacts']) {
      const label = settings[lang][key];
      assert.ok(label.length <= 24, `${lang} ${key}: ${label.length} letters`);
    }
    assert.ok(settings[lang]['settings.privacyHintMessages'], lang);
  }
});
