import { chatsSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { mutedWith } from '../src/lib/notifychoices.js';

// SYNC1-APP-WIRE: what another device of the account did shows in this window: the unread counter, the bell of a
// silenced chat, and the words about a call taken there.
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

test('the bell follows the node: set by a silence that runs, cleared by none or a past one', () => {
  const none = new Set();
  const on = mutedWith(none, 'c1', 2000, 1000);
  assert.deepEqual([...on], ['c1']);
  assert.equal(mutedWith(on, 'c1', 2000, 1000), on, 'no change, the same set');
  assert.equal(mutedWith(on, 'c1', 0, 1000).has('c1'), false);
  assert.equal(mutedWith(on, 'c1', 999, 1000).has('c1'), false);
  assert.equal(mutedWith(none, 'c1', 0, 1000), none);
});

test('the window reads the silence again on a change from another device and when the list is loaded', () => {
  const store = chatsSource();
  assert.match(store, /if \(ev\.prefs && !ev\.ref\.channel\) await mutedFromNode\(id, ev\.ref\);/);
  const load = store.slice(store.indexOf('export async function loadChats'));
  assert.match(load.slice(0, load.indexOf('\n}')), /mutedFromNode\(c\.id, c\.ref\)/);
  // the unread counter is the node's own with every change of a chat
  assert.match(store, /unread: open && get\(focused\) \? 0 : line\.unread/);
});

test('a ring taken on another device is said to be so, in both languages', () => {
  const store = read('../src/lib/stores/call.store.js');
  const on = store.slice(store.indexOf("EventsOn('call:elsewhere'"));
  assert.match(on.slice(0, on.indexOf('\n        });')), /incomingCall\.set\(null\);\s*endedBy\('call\.notice\.elsewhere'\)/);
  const words = read('../src/lib/i18n/ns/call.js');
  assert.equal(words.match(/'call\.notice\.elsewhere':/g)?.length, 2);
});
