import { test } from 'node:test';
import assert from 'node:assert/strict';
import boot from '../src/lib/i18n/ns/boot.js';
import { readFileSync } from 'node:fs';

const source = (p) => readFileSync(new URL(`../src/lib/${p}`, import.meta.url), 'utf8');

// the nodes remembered for the days the entry nodes are silent
test('the window says that it connects through remembered nodes, lists them and forgets them', () => {
  assert.equal(boot.ru['boot.viaRemembered'], 'Узлы входа не отвечают — подключение через запомненные узлы');
  const shell = source('views/Shell.svelte');
  assert.match(shell, /entries\?\.viaRemembered/);
  assert.match(shell, /\$t\('boot\.viaRemembered'\)/);
  assert.doesNotMatch(shell, /if \(!online\) \{\s*try \{ entries/, 'the status is read when connected too');
  const card = source('components/BootstrapCard.svelte');
  assert.match(card, /st\.remembered/);
  assert.match(card, /forget\(n\.id\)/);
  assert.match(card, /forget\(''\)/);
  assert.match(card, /App\.ForgetRemembered\(id\)/);
  for (const role of ['Entry', 'Relay', 'Mailbox']) assert.ok(boot.ru[`boot.role${role}`] && boot.en[`boot.role${role}`], role);
});

// T5.6: the entry-nodes screen has every text in both languages, and the v2 format hint names the
// forms a user can paste.
test('every entry-nodes text has an English and a Russian version', () => {
  for (const k of Object.keys(boot.ru).filter((k) => k.startsWith('boot.'))) {
    assert.ok(boot.en[k], `en ${k}`);
  }
  for (const k of Object.keys(boot.en).filter((k) => k.startsWith('boot.'))) {
    assert.ok(boot.ru[k], `ru ${k}`);
  }
});

test('the entry-list update source is named in both languages, with every failure class', () => {
  const classes = ['Malformed', 'Signature', 'Expired', 'Stale', 'TooLarge', 'Source', 'Chain', 'Network', 'Other'];
  for (const lang of ['en', 'ru']) {
    assert.ok(boot[lang]['boot.source'], `${lang} source`);
    assert.ok(boot[lang]['boot.srcOff'], `${lang} off`);
    assert.ok(boot[lang]['boot.srcMirror'], `${lang} mirror`);
    assert.ok(boot[lang]['boot.srcUpdated'], `${lang} updated`);
    for (const c of classes) assert.ok(boot[lang][`boot.srcErr${c}`], `${lang} ${c}`);
  }
});

test('the screen names the check, the switch-off and the v2 list forms', () => {
  assert.equal(boot.ru['boot.title'], 'Узлы входа');
  assert.ok(boot.en['boot.check']);
  assert.ok(boot.ru['boot.check']);
  assert.ok(boot.en['boot.disabled']);
  assert.match(boot.en['boot.formatV2'], /echofog:\/\/join\?v=2&card=/);
  assert.match(boot.en['boot.formatV2'], /reality2-tcp:\/\//);
  assert.match(boot.en['boot.formatV2'], /noise3:\/\//);
  assert.match(boot.ru['boot.formatV2'], /noise3:\/\//);
});
