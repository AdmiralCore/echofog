import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import devguard from '../src/lib/i18n/ns/devguard.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

// SEC-REST-1c: a profile that opens without its password ("Remember") is not locked by idle, so the
// card of the auto-lock says so instead of leaving a delay that does nothing.
test('the auto-lock card warns when the profile is remembered', () => {
  const card = read('../src/lib/components/DeviceGuardCard.svelte');
  assert.match(card, /GetRememberedUnlock/);
  assert.match(card, /devguard\.rememberedNote/);
  for (const lang of ['en', 'ru']) {
    assert.ok(devguard[lang]['devguard.rememberedNote'], lang);
  }
  assert.match(devguard.ru['devguard.rememberedNote'], /блокировка по простою не действует/);
  assert.match(devguard.en['devguard.rememberedNote'], /idle/i);
});
