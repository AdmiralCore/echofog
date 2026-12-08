import { callSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { hostRings, callName, followHost } from '../src/lib/phonecall.js';

// E19-CALL-RING-UI-1: on the phone the host rings and the user answers there; the page follows.

test('the page leaves the ringing to a host that has calls', () => {
  assert.equal(hostRings(undefined), false);
  assert.equal(hostRings({}), false);
  assert.equal(hostRings({ __efandroid: {} }), false);
  assert.equal(hostRings({ __efandroid: { call: {} } }), true);
});

test('the other side is shown by a name, never by an identifier', () => {
  assert.equal(callName('Аня', 'Без имени'), 'Аня');
  assert.equal(callName('Аня · Общая комната', 'Без имени'), 'Аня · Общая комната');
  for (const none of ['', '  ', undefined, null, 'ab12cd34ef56', 'AB12CD34EF56AB12', 'ab12cd34ef56…', 'ab12cd34ef56...', 'ab12cd…ef56']) {
    assert.equal(callName(none, 'Без имени'), 'Без имени', String(none));
  }
});

function hostWith(rings) {
  return { asked: 0, accepted() { this.asked += 1; return Promise.resolve(rings.shift() ?? null); } };
}

test('an accepted ring is taken at the start and when the host says so; a hang-up ends the call', async () => {
  const first = { callId: 'a', coordinator: 'k', from: 'f', name: 'Аня' };
  const second = { callId: 'b', coordinator: 'k', from: 'g', name: null };
  const host = hostWith([first, second, null, {}]);
  const handlers = new Map();
  const on = (name, fn) => { handlers.set(name, fn); return () => handlers.delete(name); };
  const answered = [];
  let ended = 0;
  const stop = followHost({ host, on, accept: (r) => answered.push(r), end: () => { ended += 1; } });
  await new Promise((r) => setImmediate(r));
  assert.deepEqual(answered, [first]);
  await handlers.get('call:accept')();
  assert.deepEqual(answered, [first, second]);
  await handlers.get('call:accept')();
  await handlers.get('call:accept')();
  assert.deepEqual(answered, [first, second], 'nothing to accept');
  handlers.get('call:hangup')();
  assert.equal(ended, 1);
  stop();
  assert.equal(handlers.size, 0);
});

test('a host that cannot be asked accepts nothing', async () => {
  const answered = [];
  followHost({ host: { accepted: () => Promise.reject(new Error('gone')) }, on: () => () => {}, accept: (r) => answered.push(r), end: () => {} });
  await new Promise((r) => setImmediate(r));
  assert.deepEqual(answered, []);
});

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the store and the screens of a call follow the host', () => {
  const store = src('stores/call.store.js');
  assert.match(store, /EventsOn\('call:incoming', async \(ev\) => \{\s*if \(!ev \|\| hostRings\(globalThis\.window\)\) return;/);
  assert.match(store, /followHost\(\{/);
  assert.match(store, /export function ringIncoming\([^)]*\) \{\s*if \(!offers\('groupCall'\)\) return;/);
  assert.match(callSource(), /EventsOn\('call:resync'/);
  const overlay = src('components/ui/CallOverlay.svelte');
  assert.match(overlay, /<PhoneCall \/>/);
  const screen = src('components/call/PhoneCall.svelte');
  assert.match(screen, /callName\(\$peerInfo\.alias/);
  assert.match(screen, /formatDuration\(\$callDuration\)/);
  assert.match(screen, /on:click=\{toggleMute\}/);
  assert.match(screen, /on:click=\{endCall\}/);
});

// PHONE-GROUP-CALL-1: a call of a group or of a voice room works on the phone; its screen lists who is in it and says "leave".
test('the phone offers the calls of groups and rooms, and their screen lists the members', async () => {
  const { offers } = await import('../src/lib/platform.js');
  globalThis.window = { __efandroid: {} };
  assert.equal(offers('groupCall'), true);
  assert.equal(offers('videoCall'), true);
  assert.equal(offers('screenShare'), false);
  delete globalThis.window;
  const screen = src('components/call/PhoneCall.svelte');
  assert.match(screen, /\$: group = \(\$peerInfo\.chatId \|\| ''\)\.startsWith\('g:'\);/);
  assert.match(screen, /\{#if group\}\s*<ul class="members"/);
  assert.match(screen, /\$t\(group \? 'call\.phone\.leave' : 'call\.phone\.end'\)/);
});
