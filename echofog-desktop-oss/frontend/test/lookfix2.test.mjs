import { test } from 'node:test';
import assert from 'node:assert/strict';
import look from '../src/lib/i18n/ns/look.js';
import { rd } from './colorlab.mjs';

// LOOK-FIX-2, defect 2: the tab "Windows and background" showed the raw key look.bg.state.scene. WindowsTab writes
// $t('look.bg.state.' + z.type), so every type a zone can have must have its key, in every language.
const tab = rd('../src/lib/features/look/WindowsTab.svelte');
const zones = rd('../src/lib/stores/zones.js');

// the types a zone can have: what validZone accepts, plus 'theme' (the default)
function zoneTypes() {
  const list = zones.match(/\[((?:'[a-z]+',?\s*)+)\]\.includes\(z\.type\)/);
  assert.ok(list, 'validZone lists the plain types');
  const types = new Set(['theme']);
  for (const m of list[1].matchAll(/'([a-z]+)'/g)) types.add(m[1]);
  for (const m of zones.matchAll(/z\.type === '([a-z]+)'/g)) types.add(m[1]);
  for (const m of zones.matchAll(/type: '([a-z]+)'/g)) types.add(m[1]);
  return [...types];
}

test('the tab builds the state key from the zone type (the form this guard reads)', () => {
  assert.match(tab, /\$t\('look\.bg\.state\.' \+ z\.type\)/);
});

test('every zone type has look.bg.state.<type> in every language (the raw key "look.bg.state.scene" was on screen)', () => {
  const types = zoneTypes();
  for (const need of ['theme', 'color', 'image', 'video', 'scene']) assert.ok(types.includes(need), 'type read: ' + need);
  const langs = Object.keys(look);
  assert.ok(langs.includes('en') && langs.includes('ru'));
  for (const lang of langs) for (const type of types) {
    const v = look[lang]['look.bg.state.' + type];
    assert.ok(typeof v === 'string' && v.length > 0, `${lang}: look.bg.state.${type}`);
  }
});
