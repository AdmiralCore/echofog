import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// E19-READ-TOGGLE-1: the read receipts switch must not hide behind the settings of who may write and call (the phone
// answers those since E19-PHONE-E29-1: test/phone-e29.test.mjs).

const card = readFileSync(new URL('../src/lib/components/PrivacyCard.svelte', import.meta.url), 'utf8');

test('the read receipts switch stands on its own', () => {
  // the block of the privacy selects is closed before the switch begins
  assert.match(card, /\{\/if\}\s*\{#if receipts !== null\}\s*<label class="check">/);
});

test('the phone does not ask for what it lacks, and does not wait for it', () => {
  assert.match(card, /const whoWrites = offers\('whoWrites'\);/);
  assert.match(card, /if \(whoWrites\) privacy = await App\.GetPrivacy\(\);/);
  assert.match(card, /\{:else if !error\}/);
});
