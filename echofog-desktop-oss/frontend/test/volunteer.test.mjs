import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { checkLines, canTurnOn, showToggle } from '../src/lib/volunteer.js';
import strings from '../src/lib/i18n/ns/volunteer.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const base = { protocol: 2, enabled: false, checked: false, offer: false, failed: [] };

test('the self-check is told step by step, in words', () => {
  assert.deepEqual(checkLines(base), [], 'nothing is claimed before a check');
  const lines = checkLines({ ...base, checked: true, failed: ['port', 'outside'] });
  assert.deepEqual(lines.map((l) => [l.id, l.ok]), [['public-ip', true], ['port', false], ['outside', false], ['always-on', true]]);
  for (const l of lines) for (const lang of ['en', 'ru']) assert.ok(strings[lang][l.key], `${lang} ${l.key}`);
});

test('the role is offered only after a passed self-check; a role that is on can always be turned off', () => {
  assert.equal(showToggle(base), false);
  assert.equal(showToggle({ ...base, checked: true, failed: ['port'] }), false);
  assert.equal(showToggle({ ...base, checked: true, offer: true }), true);
  assert.equal(showToggle({ ...base, enabled: true }), true);
  assert.equal(canTurnOn({ ...base, checked: true, offer: true }), true);
  assert.equal(canTurnOn({ ...base, enabled: true }), false);
  assert.equal(showToggle(null), false);
  assert.equal(showToggle({ protocol: 1 }), false);
});

test('the card is in the settings and says that others do not find the server yet', () => {
  assert.match(read('../src/lib/views/Settings.svelte'), /shown\('volunteer'\)[^\n]*<VolunteerCard/);
  const card = read('../src/lib/components/VolunteerCard.svelte');
  assert.match(card, /!st\.published[\s\S]{0,200}volunteer\.unpublished/);
  for (const m of ['GetVolunteer', 'CheckVolunteer', 'SetVolunteer']) {
    assert.ok(card.includes(`App.${m}(`), m);
    assert.ok(read('../wailsjs/go/main/App.js').includes(`'${m}'`), m);
    assert.ok(read('../src/lib/dev/mock.js').includes(`${m}(`), m);
  }
  assert.deepEqual(Object.keys(strings.ru).sort(), Object.keys(strings.en).sort());
});

test('an anchor that will not probe yet is a wait, not a closed port', () => {
  const lines = checkLines({ protocol: 2, checked: true, offer: false, retryMinutes: 7, failed: ['port', 'outside'] });
  assert.deepEqual(lines.map((l) => l.key), [
    'volunteer.step.public-ip.ok', 'volunteer.step.port.wait', 'volunteer.step.outside.wait', 'volunteer.step.always-on.ok',
  ]);
});
