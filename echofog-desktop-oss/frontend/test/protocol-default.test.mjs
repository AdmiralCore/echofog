import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import protocol from '../src/lib/i18n/ns/protocol.js';
import chats from '../src/lib/i18n/ns/chats.js';

// CONTACT-LINK-ANY-1 (fix 2): protocol 2 is the default, so a window on protocol 1 was asked for it:
// the choice is kept, and the window says that protocol 1 is out of date.
const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the app shows a note while it runs protocol 1, and not before the protocol is known', () => {
  const shell = src('views/Shell.svelte');
  assert.match(shell, /import \{ isV2, protocolKnown \} from '\.\.\/stores\/protocol\.js'/);
  assert.match(shell, /\{#if \$protocolKnown && !\$isV2 && !oldProtocolHidden\}[\s\S]{0,600}\$t\('protocol\.oldNote'\)/);
});

test('the note says in both languages that protocol 1 is out of date and unseen by protocol 2', () => {
  assert.equal(protocol.ru['protocol.oldNote'],
    'Протокол 1 устарел: контакты протокола 2 этот профиль не видят. Протокол меняется в настройках и применяется после перезапуска.');
  assert.equal(protocol.en['protocol.oldNote'],
    'Protocol 1 is out of date: contacts on protocol 2 cannot see this profile. The protocol is changed in Settings and applies after a restart.');
  assert.match(chats.ru['chats.meOldProtocol'], /^Протокол 1 устарел/);
  assert.match(chats.en['chats.meOldProtocol'], /^Protocol 1 is out of date/);
});

test('the settings card names protocol 2 as the one to use and warns about protocol 1', () => {
  assert.equal(protocol.ru['protocol.v1'], 'Версия 1 (устарела)');
  assert.equal(protocol.ru['protocol.v2'], 'Версия 2');
  assert.equal(protocol.en['protocol.v1'], 'Version 1 (out of date)');
  assert.equal(protocol.en['protocol.v2'], 'Version 2');
  for (const l of ['ru', 'en']) {
    assert.ok(protocol[l]['protocol.warn1'], l);
    assert.equal(protocol[l]['protocol.warn2'], undefined, l + ': version 2 is no longer warned about');
    assert.doesNotMatch(protocol[l]['protocol.hint'], /работает в версии 1|keeps working in version 1/);
  }
  const card = src('components/ProtocolCard.svelte');
  assert.match(card, /\{#if Number\(want\) === 1\}<p class="small warn">\{\$t\('protocol\.warn1'\)\}<\/p>\{\/if\}/);
  assert.match(card, /let want = 2;/);
  assert.match(card, /want = st\.next \|\| st\.running \|\| 2;/);
});
