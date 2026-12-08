import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { linkCountryOk } from '../src/lib/linkguest.js';
import { shortRetry, SHORT_RETRY_MS } from '../src/lib/shortlink.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

test('the guest starts only with a country of the list', () => {
  assert.equal(linkCountryOk('UA'), true);
  for (const no of ['', 'ua ', 'XX', 'none', null, undefined]) assert.equal(linkCountryOk(no), false, String(no));
});

test('the guest window asks for the country, suggests none and hands it to the core', () => {
  const card = read('../src/lib/components/LinkNewDevice.svelte');
  assert.match(card, /App\.LinkGuestStart\(password, country\)/);
  assert.match(card, /let country = '';/);
  assert.match(card, /linkCountryOk\(country\)/);
  assert.doesNotMatch(card, /regionHint|askPreselect|navigator\.language/);
});

test('an open contact window asks again while the short link is not there', () => {
  assert.equal(shortRetry({ shortPending: true }), SHORT_RETRY_MS);
  assert.equal(shortRetry({ shortPending: false }), 0);
  assert.equal(shortRetry(null), 0);
  assert.match(read('../src/lib/views/Chats.svelte'), /shortRetry\(v2Link\)/);
});
