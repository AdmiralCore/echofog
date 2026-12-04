import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// E19-READ-TOGGLE-1: the phone has the read receipts setting but no privacy settings (who may write and call).
// The switch must not hide behind those, and the phone must not ask for them and show "not available" instead.

const card = readFileSync(new URL('../src/lib/components/PrivacyCard.svelte', import.meta.url), 'utf8');

test('the read receipts switch stands on its own', () => {
  // the block of the privacy selects is closed before the switch begins
  assert.match(card, /\{\/if\}\s*\{#if receipts !== null\}\s*<label class="check">/);
});

test('the phone does not ask for what it lacks, and does not wait for it', () => {
  assert.match(card, /const onPhone = typeof window !== 'undefined' && !!window\.__efandroid;/);
  assert.match(card, /onMount\(\(\) => \{\s*if \(!onPhone\) load\(\);\s*loadReceipts\(\);/);
  assert.match(card, /\{:else if !error && !onPhone\}/);
});
