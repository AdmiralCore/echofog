import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

test('the switch "Theme effects" stands in the panel Appearance and in the settings', () => {
  const panel = src('../src/lib/features/look/LookPanel.svelte');
  assert.match(panel, /import FxToggle from/);
  assert.match(panel, /<FxToggle\s*\/>/);
  const settings = src('../src/lib/views/Settings.svelte');
  assert.match(settings, /import FxToggle from/);
  assert.match(settings, /<FxToggle\s*\/>/);
});
