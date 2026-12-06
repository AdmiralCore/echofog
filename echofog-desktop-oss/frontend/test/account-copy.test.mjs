import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { MIN_COPY_PASSWORD, copyPasswordOk, copyProblem, copySummary } from '../src/lib/accountcopy.js';

// ACCOUNT-EXPORT-1: the copy of the account in Settings.
const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the password of a copy is not short and not blank', () => {
  assert.equal(MIN_COPY_PASSWORD, 8);
  assert.equal(copyPasswordOk('1234567'), false);
  assert.equal(copyPasswordOk('        '), false);
  assert.equal(copyPasswordOk('восемь символов'), true);
});

test('what went wrong is told apart: another account, a password or file, anything else', () => {
  assert.equal(copyProblem(new Error('Копия сделана для другого аккаунта: войдите с той же фразой восстановления')), 'other');
  assert.equal(copyProblem(new Error('Это не копия аккаунта, или пароль неверный')), 'wrong');
  assert.equal(copyProblem('disk full'), 'failed');
  assert.equal(copyProblem(null), 'failed');
});

test('the summary counts what came back and says the spaces are on their way', () => {
  assert.deepEqual(copySummary({ contacts: 3, rules: 2, profile: true, spaces: 2 }), { contacts: 3, rules: 2, profile: true, spaces: 2 });
  assert.deepEqual(copySummary(null), { contacts: 0, rules: 0, profile: false, spaces: 0 });
});

test('Settings has the card, and the card asks the node for the three steps', () => {
  assert.match(read('views/Settings.svelte'), /shown\('accountcopy'\)/);
  assert.match(read('views/Settings.svelte'), /id: 'accountcopy'/);
  const card = read('components/AccountCopyCard.svelte');
  assert.match(card, /App\.AccountCopySave\(/);
  assert.match(card, /App\.AccountCopyPick\(/);
  assert.match(card, /App\.AccountCopyOpen\(/);
  assert.match(card, /copyPasswordOk\(/);
});

test('the words exist in both languages and the Russian is plain', async () => {
  const mod = await import('../src/lib/i18n/ns/accountcopy.js');
  const keys = Object.keys(mod.default.en);
  assert.ok(keys.length >= 10);
  for (const k of keys) assert.ok(mod.default.ru[k], 'ru ' + k);
});

test('the phone offers the copy: the host answers the dialogs, the core opens the chosen copy', async () => {
  globalThis.window = { __efandroid: {} };
  const { offers, NOT_ON_PHONE, NAMES_NOT_ON_PHONE, NAMES_ANSWERED_BY_HOST } = await import('../src/lib/platform.js?acc=phone');
  assert.equal(offers('accountCopy'), true);
  assert.ok(!NOT_ON_PHONE.includes('accountCopy') && !NAMES_NOT_ON_PHONE.accountCopy);
  assert.ok(NAMES_ANSWERED_BY_HOST.includes('AccountCopySave') && NAMES_ANSWERED_BY_HOST.includes('AccountCopyPick'));
  assert.ok(!NAMES_ANSWERED_BY_HOST.includes('AccountCopyOpen'), 'the core answers it');
  delete globalThis.window;
});
