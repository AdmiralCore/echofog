import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import words from '../src/lib/i18n/ns/coreerr.js';
import { worded, wordedText } from '../src/lib/coreerr.js';
import { isNoRightError } from '../src/lib/rights.js';
import { linkErrorKey } from '../src/lib/mecontact.js';
import { saveRefusal } from '../src/lib/soundreact.js';
import { callErrorMessage, streamErrorMessage } from '../src/lib/call-errors.js';

// 1069: a failure of the core is said in the window's language, by its code.
const table = readFileSync(new URL('../../../echofog-core-oss/pkg/api/v2api/errorcodes.go', import.meta.url), 'utf8');
const codes = [...table.matchAll(/^\t\t(?:of|said)\("([a-z0-9-]+)"/gm)].map((m) => m[1]);
const say = (lang) => (key, p = {}) => (words[lang][key] ?? key).replace(/\{(\w)\}/g, (all, n) => p[n] ?? all);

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
    assert.equal(worded(raw, say('en')).message, words.en['coreerr.' + code]);
    const err = worded(new Error(raw), say('en'));
    assert.equal(err.message, words.en['coreerr.' + code]);
    assert.equal(err.code, code);
  }
});

test('an unknown code shows the core’s own text, and a text without a code is left alone', () => {
  assert.equal(worded('ef:from-a-newer-core|Русский текст', say('en')).message, 'Русский текст');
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

// 1079: no code leaves Russian in an English window, the numbers of a text included.
test('every code of the core is shown without a Russian letter in English, with its numbers', () => {
  for (const code of codes) {
    const ru = words.ru['coreerr.' + code].replace('{a}', '7').replace('{b}', '512');
    const shown = worded(`ef:${code}|${ru}`, say('en')).message;
    assert.doesNotMatch(shown, /[а-яё]/i, code);
    assert.doesNotMatch(shown, /\{\w\}/, code);
  }
  assert.equal(worded('ef:volunteer-disk|Диск: от 100 до 5000 МБ', say('en')).message, 'Disk: from 100 to 5000 MB');
  assert.equal(worded('ef:timed-out|Вы в тайм-ауте до 02.01 15:04', say('en')).message, 'You are in a time-out until 02.01 15:04');
});

test('a text the core puts into a field is said by the same words', () => {
  assert.equal(wordedText('Не удалось включить режим «весь компьютер»', say('en')), words.en['coreerr.whole-failed']);
  assert.equal(wordedText('Диск: от 100 до 5000 МБ', say('en')), 'Disk: from 100 to 5000 MB');
  assert.equal(wordedText('another text', say('en')), 'another text');
  assert.equal(wordedText('', say('en')), '');
});

test('the screens that recognise a refusal do so in English too', () => {
  const said = (code) => worded(`ef:${code}|текст`, say('en'));
  assert.ok(isNoRightError(said('no-right')));
  assert.ok(isNoRightError(said('timed-out')));
  assert.equal(linkErrorKey(said('link-waiting').message), 'chats.linkWaiting');
  assert.equal(saveRefusal(said('no-right').message, (k) => k), 'soundreact.err.rights');
  assert.equal(callErrorMessage(said('calls-off'), (k) => k), words.en['coreerr.calls-off']);
  assert.equal(streamErrorMessage(said('camera-only'), (k) => k), words.en['coreerr.camera-only']);
  assert.match(words.en['coreerr.too-often'], /^Too often/);
});

// the stores of the room and the stage keep their own filters: a coded failure passes them in any language
test('the room and the stage show a coded failure instead of their common line', () => {
  for (const f of ['stores/call.store.js', 'stores/stage.store.js']) {
    assert.match(readFileSync(new URL('../src/lib/' + f, import.meta.url), 'utf8'), /return err\?\.code \|\| /, f);
  }
});

// 1079b: "full" inside other English sentences is not a full set of sounds.
test('only a full set of sounds is said to be full', () => {
  const k = (key) => key;
  for (const code of ['read-only-device', 'link-broken', 'whole-stop-failed']) {
    assert.equal(saveRefusal(words.en['coreerr.' + code], k), 'soundreact.err.other', code);
    assert.equal(saveRefusal(words.ru['coreerr.' + code], k), 'soundreact.err.other', code);
  }
  assert.equal(saveRefusal('the sound set is full', k), 'soundreact.err.full');
  assert.equal(saveRefusal('В группе уже 24 звука', k), 'soundreact.err.full');
});
