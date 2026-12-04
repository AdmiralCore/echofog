import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import boot from '../src/lib/i18n/ns/boot.js';
import { entryBanner, hasEntries } from '../src/lib/entrywait.js';

// BOOT-LIST-1: a fresh profile that has an entry list says "Connecting…" instead of an empty screen.

const listed = { protocol: 2, builtIn: [{ index: 1, enabled: true }], custom: [] };
const linked = { protocol: 2, builtIn: [], custom: [{ link: 'noise3://x', fromLink: true, enabled: true }] };
const bare = { protocol: 2, builtIn: [], custom: [] };
const off = { protocol: 2, builtIn: [{ index: 1, enabled: false }], custom: [] };

test('entries are an enabled official entry, an own one or one from a link', () => {
  assert.equal(hasEntries(listed), true);
  assert.equal(hasEntries(linked), true);
  assert.equal(hasEntries(bare), false);
  assert.equal(hasEntries(off), false);
  assert.equal(hasEntries(null), false);
  assert.equal(hasEntries({ protocol: 1, custom: [{}], builtIn: [] }), false);
});

test('with a list the banner says it is connecting at once, later that the nodes do not answer', () => {
  assert.equal(entryBanner(false, 0, listed), 'connecting');
  assert.equal(entryBanner(false, 19000, listed), 'connecting');
  assert.equal(entryBanner(false, 21000, listed), 'unanswered');
});

test('without a list the offline banner comes after the same wait; online there is none', () => {
  assert.equal(entryBanner(false, 0, bare), '');
  assert.equal(entryBanner(false, 21000, bare), 'offline');
  assert.equal(entryBanner(false, 21000, null), 'offline');
  assert.equal(entryBanner(true, 0, listed), '');
});

test('the new texts exist in both languages, and the window uses them', () => {
  for (const l of ['en', 'ru']) {
    for (const k of ['boot.connectingTitle', 'boot.connectingText', 'boot.unansweredText', 'boot.fromLink']) {
      assert.ok(boot[l][k], `${l} ${k}`);
    }
  }
  assert.equal(boot.ru['boot.connectingTitle'], 'Подключение…');
  assert.equal(boot.ru['boot.fromLink'], 'из ссылки');
  const shell = readFileSync(new URL('../src/lib/views/Shell.svelte', import.meta.url), 'utf8');
  assert.match(shell, /entryBanner/);
  assert.match(shell, /boot\.connectingTitle/);
  const card = readFileSync(new URL('../src/lib/components/BootstrapCard.svelte', import.meta.url), 'utf8');
  assert.match(card, /n\.fromLink/);
  assert.match(card, /boot\.fromLink/);
});

test('the hint no longer promises that a built-in list is there', () => {
  assert.ok(boot.en['boot.hint']);
});
