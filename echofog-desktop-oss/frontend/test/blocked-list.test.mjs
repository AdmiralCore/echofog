import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const CARD = readFileSync(new URL('../src/lib/components/PrivacyCard.svelte', import.meta.url), 'utf8');

test('the list of blocked people shows a date only when the time of the block is known', () => {
  assert.match(CARD, /\{#if b\.at\}<span class="small faint">· \{when\(b\.at, \$lang\)\}<\/span>\{\/if\}/);
});
