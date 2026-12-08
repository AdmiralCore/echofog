import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { linkCountryOk } from '../src/lib/linkguest.js';
import { askLink, shortRetry, SHORT_RETRY_MS } from '../src/lib/shortlink.js';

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
  const view = read('../src/lib/views/Chats.svelte');
  assert.match(view, /await askLink\(\{/);
  assert.match(view, /again: \(ms\) => \(linkTimer = setTimeout\(loadMyLink, ms\)\)/);
});

// the answers of the core one after another; an Error is thrown
async function ask(answers, shown = null) {
  const seen = { shown, delays: [], failed: [] };
  for (const answer of answers) {
    await askLink({
      shown: seen.shown,
      get: async () => { if (answer instanceof Error) throw answer; return answer; },
      show: (v) => (seen.shown = v),
      again: (ms) => seen.delays.push(ms),
      fail: (err) => seen.failed.push(err.message),
    });
  }
  return seen;
}

test('the long link is asked for again until the short one takes its place', async () => {
  const long = { link: 'long', shortPending: true };
  const short = { link: 'short', shortPending: false };
  const seen = await ask([long, new Error('busy'), short]);
  assert.deepEqual(seen.delays, [SHORT_RETRY_MS, SHORT_RETRY_MS]);
  assert.equal(seen.shown, short);
  assert.deepEqual(seen.failed, [], 'a shown link stays through an error');
});

test('an error with no link to keep is handed on, and no retry of the short link follows', async () => {
  const seen = await ask([new Error('no node')]);
  assert.deepEqual(seen.failed, ['no node']);
  assert.deepEqual(seen.delays, []);
});
