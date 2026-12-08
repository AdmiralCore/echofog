import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { POLL_MS, codeText, linkPasswordOk, linkProblem, linkStep } from '../src/lib/linkguest.js';

// MULTIDEVICE-2B-4: the first-run screen of a new device.
const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the link starts only with a password that is long enough and typed twice the same', () => {
  assert.equal(linkPasswordOk('1234567', '1234567'), false);
  assert.equal(linkPasswordOk('12345678', '12345679'), false);
  assert.equal(linkPasswordOk('12345678', '12345678'), true);
});

test('an old invitation is told apart from any other failure', () => {
  assert.equal(linkProblem(new Error('devlink: the invitation has expired')), 'expired');
  assert.equal(linkProblem('disk full'), 'failed');
  assert.equal(linkProblem(null), 'failed');
});

test('the step follows the core: waiting, the digits, done', () => {
  assert.equal(linkStep(null), 'wait');
  assert.equal(linkStep({ code: '', done: false }), 'wait');
  assert.equal(linkStep({ code: '482913', done: false }), 'code');
  assert.equal(linkStep({ code: '482913', done: true }), 'done');
  assert.equal(codeText('482913'), '482 913');
  assert.ok(POLL_MS >= 500);
});

test('the screen asks the core for the invitation, the code and the end, and warns about full access', () => {
  const card = read('components/LinkNewDevice.svelte');
  for (const name of ['LinkGuestStart', 'LinkGuestState', 'LinkGuestMatched', 'LinkGuestCancel']) assert.match(card, new RegExp('App\\.' + name + '\\('));
  assert.match(card, /linkguest\.warn/);
  assert.match(card, /linkguest\.noCopy/);
  assert.match(read('views/Auth.svelte'), /<LinkNewDevice \/>/);
  assert.match(read('views/Auth.svelte'), /id: 'link'/);
});

test('every text of the screen exists in both languages', () => {
  const ns = read('i18n/ns/linkguest.js');
  const used = [...read('components/LinkNewDevice.svelte').matchAll(/'(linkguest\.[a-zA-Z]+)'/g)].map((m) => m[1]);
  for (const key of new Set(used)) assert.equal(ns.split(`'${key}'`).length - 1, 2, key);
});
