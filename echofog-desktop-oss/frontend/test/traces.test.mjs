import { test } from 'node:test';
import assert from 'node:assert/strict';
import { forgetLocalTraces, KEEP_KEYS } from '../src/lib/traces.js';

// SEC-REST-1: the page's storage outlives a deleted profile. What names chats, groups, people or drafts goes; how the
// window looks stays.

function memStorage(init) {
  const m = new Map(Object.entries(init));
  return {
    get length() { return m.size; },
    key: (i) => [...m.keys()][i] ?? null,
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => m.set(k, String(v)),
    removeItem: (k) => m.delete(k),
    keys: () => [...m.keys()].sort(),
  };
}

test('a deleted profile leaves no chat, group or person in the page storage', () => {
  const s = memStorage({
    'echofog.theme': 'dark',
    'echofog.locale': 'ru',
    'echofog.displayName': 'Марта',
    'echofog.feed': '{"g":["abcd"]}',
    'echofog.invite.0123456789abcdef': 'x',
    'echofog.avatarLive.draft': '...',
    'ef.firstLinkSkipped': '1',
  });
  const removed = forgetLocalTraces(s);
  assert.deepEqual(s.keys(), ['echofog.locale', 'echofog.theme']);
  assert.equal(removed, 5);
});

test('the kept keys are only how the window looks and sounds', () => {
  for (const k of KEEP_KEYS) assert.match(k, /^echofog\.(theme|locale|motion|reduceMotion|sounds|navCollapsed|chatsWidth|chatsCollapsed|logsOrder|membersPanel|muted|devices|call\.layout|overlay)$/);
});

test('a storage that throws does not break the deletion', () => {
  const bad = { get length() { throw new Error('denied'); } };
  assert.equal(forgetLocalTraces(bad), 0);
});
