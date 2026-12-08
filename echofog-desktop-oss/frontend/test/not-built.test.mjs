import { test } from 'node:test';
import assert from 'node:assert/strict';
import shell from '../src/lib/i18n/ns/shell.js';
import * as rights from '../src/lib/rights.js';
import * as coreerr from '../src/lib/coreerr.js';

// V2-STUBS-REST-1: whatever still reaches the core's "not built" answer on protocol 2 is shown to the
// person in plain neutral words, and the log keeps the method. The real api.js runs here; the language
// and the log are stubbed (see hooks.mjs, `?stubbed`).

const RAW = 'v2 ещё не собран';
const logged = [];
let lang = 'ru';
const stubs = {
  './i18n/index.js': { tr: (k) => shell[lang][k] || k },
  './uilog.js': { log: { warn: (component, msg, attrs) => logged.push({ component, msg, attrs }), debug: () => {} } },
  './rights.js': rights,
  './coreerr.js': coreerr,
};
globalThis.__stub = (spec) => stubs[spec] || {};

let reject;
globalThis.window = { go: { main: { App: new Proxy({}, { get: () => () => Promise.reject(reject) }) } } };
const { App, errText } = await import('../src/lib/api.js?stubbed');

async function failure(method, error) {
  reject = error;
  logged.length = 0;
  try {
    await App[method]('secret-argument');
  } catch (err) {
    return err;
  }
  assert.fail(method + ' did not fail');
}

for (const [l, text] of [['ru', 'Пока недоступно в этой версии'], ['en', 'Not available in this version yet']]) {
  test(`the core's "not built" is shown in plain words (${l}) and the log names the method`, async () => {
    lang = l;
    // Wails rejects with the error's text, a plain string; a wrapped error keeps the words inside it
    for (const error of [RAW, new Error(RAW), 'join the call: ' + RAW]) {
      const err = await failure('NewContactX', error);
      assert.equal(errText(err), text);
      assert.ok(!String(err).includes('не собран'), 'the raw text does not reach the screen');
      assert.equal(err.code, 'v2-not-built');
      assert.equal(logged.length, 1);
      assert.equal(logged[0].attrs.method, 'NewContactX');
      assert.ok(!JSON.stringify(logged).includes('secret-argument'), 'arguments stay out of the log');
    }
  });
}

test('a call that hits "not built" keeps its own plain line, in English too', async () => {
  lang = 'en';
  const err = await failure('StartCallX', RAW);
  const { callErrorMessage, streamErrorMessage } = await import('../src/lib/call-errors.js');
  const tr = (key) => key;
  assert.equal(callErrorMessage(err, tr), 'call.err.unavailable');
  assert.equal(streamErrorMessage(err, tr), 'call.err.unavailable');
});

test('any other refusal reaches the caller unchanged', async () => {
  const err = await failure('ChatSend', 'Такого контакта нет');
  assert.equal(err, 'Такого контакта нет');
  assert.equal(logged[0].attrs.method, 'ChatSend');
});

test('the neutral text is in both languages and has no past-tense form about the person', () => {
  for (const l of ['en', 'ru']) assert.ok(shell[l]['shell.notInVersion'], l);
  assert.doesNotMatch(shell.ru['shell.notInVersion'], /сделал|выбрал/i);
});

// UI-POLISH-2: a "no right" answer is an expected refusal: it is not logged as a warning
test('a no-right answer goes to the debug log, not the warning log', async () => {
  const err = await failure('GroupBans', 'Для этого действия не хватает прав');
  assert.equal(err, 'Для этого действия не хватает прав');
  assert.equal(logged.length, 0, 'no warning for a refusal of rights');
});
