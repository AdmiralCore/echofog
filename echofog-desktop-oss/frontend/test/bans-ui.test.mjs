import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import chats from '../src/lib/i18n/ns/chats.js';

// The banned list of a group: the window reads it from the core (only those who may ban get it)
// and lifts a ban by the account's node. The Wails bindings and the desktop side carry both calls.
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const info = read('../src/lib/features/chat/ChatInfo.svelte');
const bindings = read('../wailsjs/go/main/App.js');
const dts = read('../wailsjs/go/main/App.d.ts');
const desktop = read('../../app_groups.go');

test('the group panel lists the banned accounts and lifts a ban', () => {
  assert.match(info, /App\.GroupBans\(id\)/, 'the list comes from the core');
  assert.match(info, /App\.UnbanGroupMember\(conv\.groupId, node\)/, 'a ban is lifted by its node');
  assert.match(info, /\{#if group && bans\.length\}/, 'the list shows only when there is one');
  assert.match(info, /\$t\('chats\.unban'\)/);
});

test('the bindings and the desktop side carry both calls', () => {
  assert.match(bindings, /export function UnbanGroupMember\(arg1, arg2\)/);
  assert.match(bindings, /export function GroupBans\(arg1\)/);
  assert.match(dts, /export function GroupBans\(arg1:string\):Promise<Array<string>>;/);
  assert.match(desktop, /func \(a \*App\) UnbanGroupMember\(groupID, memberID string\) error/);
  assert.match(desktop, /func \(a \*App\) GroupBans\(groupID string\) \(\[\]string, error\)/);
});

test('the banned-list texts exist in English and Russian', () => {
  for (const lang of ['en', 'ru']) {
    assert.ok(chats[lang]['chats.bansCount'], `${lang} chats.bansCount`);
    assert.ok(chats[lang]['chats.unban'], `${lang} chats.unban`);
  }
});
