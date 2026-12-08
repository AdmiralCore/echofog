import { chatsSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { SCOPE_MODES, NOTIFY_MODES, badgeLabels, resolveMode, soundFor } from '../src/lib/notifychoices.js';

// CHANNEL-UNREAD-NOTIFY-1: counters "N" and "@N", and a rule per channel / category / space that is inherited.
const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('a channel can follow the one above it: inherit is a choice of a channel, not of a chat', () => {
  assert.deepEqual(SCOPE_MODES, ['inherit', 'all', 'mentions', 'none']);
  assert.deepEqual(NOTIFY_MODES, ['all', 'mentions', 'none']);
});

test('the badges: the unread count and the mentions apart, a big count capped', () => {
  assert.deepEqual(badgeLabels(0, 0), { n: '', at: '' });
  assert.deepEqual(badgeLabels(3, 0), { n: '3', at: '' });
  assert.deepEqual(badgeLabels(5, 2), { n: '5', at: '@2' });
  assert.deepEqual(badgeLabels(120, 100), { n: '99+', at: '@99+' });
  assert.deepEqual(badgeLabels(0, 2), { n: '', at: '@2' });
});

test('the rule is the nearest one set: channel, category, space, else all', () => {
  assert.equal(resolveMode(['none', 'all', 'mentions']), 'none');
  assert.equal(resolveMode(['inherit', 'mentions', 'none']), 'mentions');
  assert.equal(resolveMode(['inherit', 'inherit', 'none']), 'none');
  assert.equal(resolveMode(['inherit', '', undefined]), 'all');
  assert.equal(resolveMode([]), 'all');
  assert.equal(soundFor({ mode: resolveMode(['inherit', 'mentions']), nowSec: 1, mention: false }), false);
});

test('the window passes inherit to the node and the node scope "*" is the whole space', () => {
  const s = read('chatnotify.js');
  assert.match(s, /SCOPE_MODES/);
  assert.match(chatsSource(), /resolveMode\(/);
});

test('the counters and the rule are drawn: channel row, space rail, channel menu', () => {
  assert.match(read('features/chat/ChannelRow.svelte'), /badgeLabels\(/);
  assert.match(read('features/chat/ChannelRow.svelte'), /\{lab\.at\}/);
  assert.match(read('features/chat/SpacesRail.svelte'), /badgeLabels\(/);
  assert.match(read('features/chat/ChannelBar.svelte'), /NotifyChoice/);
  assert.match(read('features/chat/NotifyChoice.svelte'), /export let channel/);
  assert.match(read('features/chat/ChatInfo.svelte'), /channel=\{group \? '\*'/);
});

test('the words exist in both languages', async () => {
  const mod = await import('../src/lib/i18n/ns/chatnotify.js');
  for (const lang of ['en', 'ru']) assert.ok(mod.default[lang]['chatnotify.inherit'], lang);
});

test('the phone offers the notification rules of a channel, and its core answers the names', async () => {
  globalThis.window = { __efandroid: {} };
  const { offers, NOT_ON_PHONE, NAMES_NOT_ON_PHONE } = await import('../src/lib/platform.js?notify=phone');
  assert.equal(offers('notify'), true);
  assert.ok(!NOT_ON_PHONE.includes('notify') && !NAMES_NOT_ON_PHONE.notify);
  delete globalThis.window;
});
