import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import auth from '../src/lib/i18n/ns/auth.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
// session.js cannot be loaded under node (the texts are gathered by the bundler), so its wiring is read
function fn(src, name) {
  const at = src.indexOf(`export async function ${name}(`);
  if (at < 0) return '';
  return src.slice(at, src.indexOf('\n}', at) + 2);
}

test('a restore by phrase leaves a note only after it went through, and only a restore does', () => {
  const src = read('../src/lib/stores/session.js');
  assert.match(fn(src, 'restore'), /await App\.Recover\([\s\S]*?await start\(\);\s*restoredNote\.set\(true\);/);
  assert.equal(src.split('restoredNote.set(true)').length, 2, 'no other way sets it');
});

test('the note does not follow into another profile', () => {
  assert.match(fn(read('../src/lib/stores/session.js'), 'logout'), /restoredNote\.set\(false\)/);
});

test('the note says in both languages that the phrase holds no contacts, and what to do', () => {
  assert.equal(auth.ru['auth.restoredNote'], 'Контакты и пространства не хранятся во фразе. Попросите контакты прислать ссылку заново или отправьте им свою.');
  assert.equal(auth.en['auth.restoredNote'], 'Contacts and spaces are not stored in the phrase. Ask your contacts to send their link again, or send them yours.');
});

test('the restore screen does not promise that a server phrase gives the same identity', () => {
  assert.doesNotMatch(auth.ru['auth.restoreHint'], /что в приложении или на серверной ноде/);
  assert.doesNotMatch(auth.en['auth.restoreHint'], /as in the app or on a server node/);
  assert.match(auth.ru['auth.restoreHint'], /серверной ноды .*другой аккаунт/);
  assert.match(auth.en['auth.restoreHint'], /server node .*another account/);
});

test('the note is on the restore screen and, after a restore, over the chat list until it is closed', () => {
  assert.match(read('../src/lib/views/Auth.svelte'), /\$t\('auth\.restoredNote'\)/);
  const chats = read('../src/lib/views/Chats.svelte');
  assert.match(chats, /\{#if \$restoredNote\}[\s\S]{0,400}\$t\('auth\.restoredNote'\)/);
  assert.match(chats, /restoredNote\.set\(false\)/);
});
