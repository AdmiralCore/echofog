// 1087: service lines of this device alone stand among the messages by time, in the language of the window.
import test from 'node:test';
import assert from 'node:assert/strict';
import { withNotices } from '../src/lib/localnotices.js';
import chats from '../src/lib/i18n/ns/chats.js';

const say = (lang) => (key, p = {}) => (chats[lang][key] ?? key).replace(/\{(\w+)\}/g, (all, n) => p[n] ?? all);
const msgs = [{ id: 'a', ts: 100 }, { id: 'b', ts: 300 }];
const codes = ['session-reset', 'code-verified', 'new-device', 'device-off'];

test('the lines stand by time and are service lines', () => {
  const out = withNotices(msgs, [{ code: 'new-device', at: 200 }, { code: 'code-verified', at: 400 }], say('en'), 'Ann', false);
  assert.deepEqual(out.map((m) => m.ts), [100, 200, 300, 400]);
  assert.ok(out[1].system && out[3].system);
  assert.equal(out[1].text, 'Ann has a new device');
  assert.equal(new Set(out.map((m) => m.id)).size, 4);
});

test('a line older than the loaded page waits for it; an unknown code is not shown', () => {
  const notices = [{ code: 'new-device', at: 50 }, { code: 'from-a-newer-core', at: 200 }];
  assert.deepEqual(withNotices(msgs, notices, say('en'), 'Ann', true).map((m) => m.id), ['a', 'b']);
  assert.equal(withNotices(msgs, notices, say('en'), 'Ann', false).length, 3);
});

test('every code has words in both languages and no Russian letter in English', () => {
  for (const code of codes) {
    const key = 'chats.local.' + code;
    assert.ok(chats.en[key] && chats.ru[key], code);
    assert.doesNotMatch(say('en')(key, { name: 'Ann' }), /[а-яё{]/i, code);
  }
});
