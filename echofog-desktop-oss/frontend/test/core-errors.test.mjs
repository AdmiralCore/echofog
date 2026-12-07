import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import words from '../src/lib/i18n/ns/coreerr.js';
import { worded } from '../src/lib/coreerr.js';

// 1069: a failure of the core is said in the window's language, by its code.
const table = readFileSync(new URL('../../../echofog-core-oss/pkg/api/v2api/errorcodes.go', import.meta.url), 'utf8');
const codes = [...table.matchAll(/^\t\t(?:of|said)\("([a-z0-9-]+)"/gm)].map((m) => m[1]);
const say = (lang) => (key) => words[lang][key] ?? key;

test('every code of the core has words in both languages', () => {
  assert.ok(codes.length >= 20, `codes found: ${codes.length}`);
  for (const lang of ['en', 'ru']) {
    assert.deepEqual(Object.keys(words[lang]).sort(), codes.map((c) => 'coreerr.' + c).sort(), lang);
  }
  for (const [key, text] of Object.entries(words.en)) assert.doesNotMatch(text, /[а-яё]/i, key);
});

test('an English window shows English, for the desktop’s string and the phone’s Error alike', () => {
  for (const code of ['unlock-profile', 'wrong-app-password', 'link-invite-expired', 'account-copy-other', 'camera-only']) {
    const raw = `ef:${code}|Русский текст`;
    assert.equal(worded(raw, say('en')), words.en['coreerr.' + code]);
    const err = worded(new Error(raw), say('en'));
    assert.equal(err.message, words.en['coreerr.' + code]);
    assert.equal(err.code, code);
  }
});

test('an unknown code shows the core’s own text, and a text without a code is left alone', () => {
  assert.equal(worded('ef:from-a-newer-core|Русский текст', say('en')), 'Русский текст');
  const plain = new Error('no relay');
  assert.equal(worded(plain, say('en')), plain);
  assert.equal(worded(undefined, say('en')), undefined);
});

test('the screens that look for words in a failure still find them in English', () => {
  assert.match(words.en['coreerr.wrong-app-password'], /wrong app password/i);
  assert.match(words.en['coreerr.account-copy-other'], /another account/i);
  assert.match(words.en['coreerr.account-copy-wrong'], /not an account copy/i);
  assert.match(words.en['coreerr.link-invite-expired'], /expired/i);
});

test('the calls to the core go through the wording', () => {
  assert.match(readFileSync(new URL('../src/lib/api.js', import.meta.url), 'utf8'), /throw worded\(err, tr\);/);
});
