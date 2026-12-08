import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { bellMuteUntil, toggleBell, BELL_MUTE_SECS } from '../src/lib/notifychoices.js';

// PHONE-MUTE-DM-1/2: the bell of a contact card silences the chat at the node (the phone's notification is the
// node's), for a time the core accepts (at most 365 days), and a refusal leaves the button as it was.
const MAX_MUTE = 365 * 24 * 3600; // app/chatlocal.go maxMute

test('the bell silences for a time within the core\'s limit, and 0 clears it', () => {
  const now = 1_800_000_000;
  assert.ok(bellMuteUntil(true, now) > now);
  assert.ok(bellMuteUntil(true, now) <= now + MAX_MUTE, 'never past maxMute');
  assert.ok(BELL_MUTE_SECS <= MAX_MUTE);
  assert.equal(bellMuteUntil(false, now), 0);
});

test('the node is told with the time, and the chat is silenced only when it accepted', async () => {
  const calls = [];
  const next = await toggleBell(new Set(), 'c1', 'ref1', async (r, u) => { calls.push([r, u]); }, 1000);
  assert.deepEqual([...next], ['c1']);
  assert.deepEqual(calls, [['ref1', 1000 + BELL_MUTE_SECS]]);
  const back = await toggleBell(next, 'c1', 'ref1', async (r, u) => { calls.push([r, u]); }, 1000);
  assert.equal(back.has('c1'), false);
  assert.deepEqual(calls[1], ['ref1', 0], 'turned back on: cleared at the node');
});

test('a refusal of the node throws and the set of silenced chats is not changed', async () => {
  const before = new Set(['c2']);
  await assert.rejects(toggleBell(before, 'c1', 'ref1', async () => { throw new Error('too long'); }, 1000), /too long/);
  assert.deepEqual([...before], ['c2'], 'the button stays where it was');
});

test('without a ref only the window is told', async () => {
  let called = false;
  const next = await toggleBell(new Set(), 'c1', undefined, async () => { called = true; }, 1000);
  assert.equal(called, false);
  assert.ok(next.has('c1'));
});

test('the card runs the bell where a refusal is shown', () => {
  const card = readFileSync(new URL('../src/lib/features/chat/ContactProfile.svelte', import.meta.url), 'utf8');
  assert.match(card, /run\(\(\) => toggleMuted\(conv\.id, conv\.ref\)\)/, 'a refusal reaches the error line');
});
