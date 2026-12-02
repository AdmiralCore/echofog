import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { countryNeed, regionHint, countryLines, COUNTRY_CODES } from '../src/lib/country.js';
import settings from '../src/lib/i18n/ns/settings.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

// COUNTRY-FIX-1: a computer whose country is neither chosen nor found runs the strictest route with
// direct connections off. The app says so and asks, instead of one line in the settings.
test('the app asks only on protocol 2, with no choice and nothing found', () => {
  assert.equal(countryNeed({ protocol: 2, code: '', source: 'unknown', detected: '' }), true);
  assert.equal(countryNeed({ protocol: 2, code: '', source: 'auto', detected: 'UA' }), false, 'found by itself');
  assert.equal(countryNeed({ protocol: 2, code: 'UA', source: 'set', detected: 'UA' }), false, 'chosen');
  assert.equal(countryNeed({ protocol: 2, code: 'none', source: 'unknown', detected: '' }), false, '"do not specify" is an answer');
  assert.equal(countryNeed({ protocol: 1 }), false, 'protocol 1 has no such setting');
  assert.equal(countryNeed(null), false);
});

test('the region of the system is only a suggestion, and only a known one', () => {
  assert.equal(regionHint(['uk-UA', 'en-US']), 'UA');
  assert.equal(regionHint(['ru']), '', 'a language alone says nothing');
  assert.equal(regionHint(['ru', 'de-DE']), 'DE');
  assert.equal(regionHint(['zh-Hans-CN']), 'CN');
  assert.equal(regionHint(['en-ZZ', 'xx']), '', 'not a country on the list');
  assert.equal(regionHint([]), '');
  assert.ok(COUNTRY_CODES.includes('UA') && COUNTRY_CODES.includes('RU'));
});

test('the card tells the automatic result and the choice apart', () => {
  assert.deepEqual(countryLines({ protocol: 2, code: 'UA', source: 'set', detected: 'UA', auto: '' }), { auto: '', chosen: 'UA' });
  assert.deepEqual(countryLines({ protocol: 2, code: 'UA', source: 'set', detected: 'UA', auto: 'RU' }), { auto: 'RU', chosen: 'UA' });
  assert.deepEqual(countryLines({ protocol: 2, code: '', source: 'auto', detected: 'DE' }), { auto: 'DE', chosen: '' });
  assert.deepEqual(countryLines({ protocol: 2, code: '', source: 'unknown', detected: '' }), { auto: '', chosen: '' });
});

test('the banner, the question and the card are wired, with their words in ru and en', () => {
  const shell = read('../src/lib/views/Shell.svelte');
  assert.match(shell, /countryNeed|\$needCountry/);
  assert.match(shell, /country\.banner/);
  assert.match(shell, /CountryAsk/);
  const card = read('../src/lib/components/CountryCard.svelte');
  assert.match(card, /country\.autoUnknown/);
  assert.match(card, /country\.selected/);
  for (const lang of ['en', 'ru']) {
    for (const k of ['country.banner', 'country.banner.go', 'country.autoUnknown', 'country.autoIs', 'country.ask.title', 'country.ask.text', 'country.ask.hint', 'country.ask.ok', 'country.ask.later']) {
      assert.ok(settings[lang][k], `${lang}: ${k}`);
    }
  }
  assert.match(settings.ru['country.banner'], /Укажите страну: без неё прямые соединения выключены/);
  assert.match(settings.ru['country.ask.title'], /В какой вы стране\?/);
});
