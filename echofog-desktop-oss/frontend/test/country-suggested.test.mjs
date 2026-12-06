import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { askPreselect } from '../src/lib/country.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

// COUNTRY-SUGGESTED-UI: the question is preset by the country of the address peers see, else by the language.
test('the suggestion of the node comes first', () => {
  const st = { protocol: 2, code: '', source: 'unknown', detected: '', suggested: 'UA' };
  assert.deepEqual(askPreselect(st, ['de-DE']), { value: 'UA', from: 'core' });
});

test('no suggestion: the region of the language', () => {
  const st = { protocol: 2, code: '', source: 'unknown', detected: '' };
  assert.deepEqual(askPreselect(st, ['de-DE']), { value: 'DE', from: 'system' });
  assert.deepEqual(askPreselect(null, ['uk-UA']), { value: 'UA', from: 'system' });
});

test('nothing at all, or a suggestion that is not on the list: empty', () => {
  assert.deepEqual(askPreselect({ protocol: 2, suggested: '' }, ['en']), { value: '', from: '' });
  assert.deepEqual(askPreselect({ protocol: 2, suggested: 'ZZ' }, ['en']), { value: '', from: '' });
});

test('the question follows the node, says where the suggestion is from, and saves the choice as its own', () => {
  const ask = read('../src/lib/components/CountryAsk.svelte');
  assert.match(ask, /askPreselect/);
  assert.match(ask, /country\.ask\.hintCore/);
  assert.match(ask, /App\.SetCountry\(value\)/);
  const settings = read('../src/lib/i18n/ns/settings.js');
  assert.match(settings, /'country\.ask\.hintCore': 'Suggested from the address you connect from: check it\./);
  assert.match(settings, /'country\.ask\.hintCore': 'Предложено по адресу подключения — проверьте\./);
});

test('the mock answers with a suggestion for the preview', () => {
  assert.match(read('../src/lib/dev/mock.js'), /suggested/);
});

// The question is polled again every 30 s (Shell): a country the person chose stays, whatever the node says later.
test('a chosen country is not taken back when the status comes again', async () => {
  const { createAsk } = await import('../src/lib/country.js');
  const ask = createAsk(['de-DE']);
  assert.deepEqual(ask.update({ protocol: 2, suggested: '' }), { value: 'DE', from: 'system' });
  assert.deepEqual(ask.update({ protocol: 2, suggested: 'UA' }), { value: 'UA', from: 'core' }, 'before a choice it follows the node');
  assert.deepEqual(ask.pick('PL'), { value: 'PL', from: '' });
  assert.deepEqual(ask.update({ protocol: 2, suggested: 'UA' }), { value: 'PL', from: '' }, 'the 30 s poll keeps the choice');
  assert.deepEqual(ask.update({ protocol: 2, suggested: 'FR' }), { value: 'PL', from: '' });
});

test('the question hands every change of the field to the choice', () => {
  const ask = read('../src/lib/components/CountryAsk.svelte');
  assert.match(ask, /createAsk\(/);
  assert.match(ask, /ask\.pick\(/);
  assert.match(ask, /on:change=/);
});
