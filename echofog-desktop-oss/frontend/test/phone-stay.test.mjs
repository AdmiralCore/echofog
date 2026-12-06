import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { showStayBanner } from '../src/lib/staybanner.js';
import en from '../src/lib/i18n/ns/android.js';

// PHONE-STAY-AND-CALL-1: the app must run in the background to get anything.
const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the banner shows on the phone only, only once the host says "not connected"', () => {
  assert.equal(showStayBanner({ phone: true, connected: false }), true, 'refused or never asked');
  assert.equal(showStayBanner({ phone: true, connected: true }), false, 'connected');
  assert.equal(showStayBanner({ phone: true, connected: null }), false, 'the host has not answered yet: no flash');
  assert.equal(showStayBanner({ phone: false, connected: false }), false, 'a computer has no such banner');
});

test('the chat list carries the banner; its button asks the host, which asks the user', () => {
  assert.match(read('views/Chats.svelte'), /<StayBanner/);
  const banner = read('components/StayBanner.svelte');
  assert.match(banner, /showStayBanner/);
  assert.match(banner, /setConnection\(true\)/, 'the page only asks; the consent dialog is the host\'s');
  assert.doesNotMatch(banner, /setItem|localStorage/, 'no memory of its own: the host knows the choice');
  assert.match(banner, /android\.stayBanner/);
});

test('the words of the banner exist in both languages', () => {
  for (const lang of ['en', 'ru']) {
    assert.ok(en[lang]['android.stayBanner'], lang + ' banner');
    assert.ok(en[lang]['android.stayBannerAction'], lang + ' action');
  }
});
