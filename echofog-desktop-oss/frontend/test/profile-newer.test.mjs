import { test } from 'node:test';
import assert from 'node:assert/strict';
import shell from '../src/lib/i18n/ns/shell.js';
import * as rights from '../src/lib/rights.js';

// A profile made by a newer build is refused by the core; the person reads why. The real api.js runs here,
// the language and the log are stubbed (hooks.mjs, `?stubbed`).
let lang = 'ru';
const stubs = {
  './i18n/index.js': { tr: (k) => shell[lang][k] || k },
  './uilog.js': { log: { warn: () => {}, debug: () => {} } },
  './rights.js': rights,
};
globalThis.__stub = (spec) => stubs[spec] || {};
const { errText } = await import('../src/lib/api.js?stubbed');

test('a profile of a newer build is said in plain words', () => {
  const core = new Error('open the v2 store: store: schema is newer than this build: store 201, this build writes 200');
  assert.match(errText(core), /более новой версией/);
  lang = 'en';
  assert.match(errText(core), /newer version of EchoFog/);
  assert.equal(errText(new Error('wrong app password')), 'wrong app password');
});
