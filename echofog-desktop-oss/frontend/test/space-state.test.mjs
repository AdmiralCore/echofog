import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import chats from '../src/lib/i18n/ns/chats.js';

// A removed or banned member's line says so, and the person may remove it from the list. The
// store carries the ended state from the core; the conversation shows it and calls the forget.
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const store = read('../src/lib/stores/chats.js');
const conv = read('../src/lib/views/Conversation.svelte');
const bindings = read('../wailsjs/go/main/App.js');
const dts = read('../wailsjs/go/main/App.d.ts');
const desktop = read('../../app_groups.go');

test('the store carries the ended state of a space', () => {
  assert.match(store, /ended: d\.ended \|\| ''/);
});

test('the conversation shows the ended state and removes the line from the list', () => {
  assert.match(conv, /\{#if conv\.kind === 'group' && conv\.ended\}/);
  assert.match(conv, /\$t\('chats\.ended\.' \+ conv\.ended\)/);
  assert.match(conv, /on:click=\{forgetEnded\}/);
  assert.match(conv, /await App\.ForgetGroup\(conv\.groupId\)/);
  assert.match(conv, /import \{ loadChats \} from '\.\.\/stores\/chats\.js'/);
});

test('the bindings and the desktop side carry ForgetGroup', () => {
  assert.match(bindings, /export function ForgetGroup\(arg1\)/);
  assert.match(dts, /export function ForgetGroup\(arg1:string\):Promise<void>;/);
  assert.match(desktop, /func \(a \*App\) ForgetGroup\(groupID string\) error/);
});

test('the ended texts and the forget button exist in English and Russian', () => {
  for (const lang of ['en', 'ru']) {
    assert.ok(chats[lang]['chats.ended.removed'], `${lang} removed`);
    assert.ok(chats[lang]['chats.ended.banned'], `${lang} banned`);
    assert.ok(chats[lang]['chats.forget'], `${lang} forget`);
  }
});
