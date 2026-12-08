import { chatsSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { labelCardLinks } from '../src/lib/linkcards.js';

// PHONE-POLISH-1: the four findings of the emulator run of APK-5.
const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const phone = async (on) => {
  globalThis.window = on ? { __efandroid: {} } : {};
  return import('../src/lib/platform.js?on=' + on);
};

// 1. what the phone lacks is not offered, so no red line comes of pressing it
test('achievements and the recap are not offered on a phone: their names are not answered there', async () => {
  const p = await phone(true);
  assert.equal(p.offers('achievements'), false);
  assert.equal((await phone(false)).offers('achievements'), true);
  assert.match(read('views/Settings.svelte'), /id: 'achieve', g: 'privacy', lacks: 'achievements'/, 'the section is left out whole');
  assert.match(read('features/chat/ChatHeader.svelte'), /offers\('achievements'\)[^\n]*dispatch\('achievements'\)/, 'the trophy of a chat');
  assert.match(read('features/chat/ChatInfo.svelte'), /offers\('achievements'\)[^\n]*wrappedOpen = true/, 'the recap of a group');
});

// 2. a phone has no keyboard: no hint of a key
test('a hint of a key is left out on a phone', async () => {
  const p = await phone(true);
  assert.equal(p.keyHint('New · Ctrl+B'), 'New');
  assert.equal(p.keyHint('Search in this chat (Ctrl+F)'), 'Search in this chat');
  assert.equal(p.keyHint('Open · Ctrl+Alt+3'), 'Open');
  assert.equal(p.keyHint('Link'), 'Link');
  assert.equal((await phone(false)).keyHint('New · Ctrl+B'), 'New · Ctrl+B');
});

function svelteFiles(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    if (e.isDirectory()) return e.name === 'dev' ? [] : svelteFiles(new URL(e.name + '/', dir));
    return e.name.endsWith('.svelte') ? [new URL(e.name, dir)] : [];
  });
}

test('no hint of a key is written in a view without a way to leave it out on a phone', () => {
  const bad = [];
  for (const f of svelteFiles(new URL('../src/lib/', import.meta.url))) {
    readFileSync(f, 'utf8').split('\n').forEach((line, i) => {
      if (/Ctrl\+|⌘|Cmd\+/.test(line) && !/onPhone\(\)|keyHint\(/.test(line) && !/^\s*(\/\/|\*|\/\*|<!--)/.test(line)) bad.push(f.pathname.split('/lib/')[1] + ':' + (i + 1));
    });
  }
  assert.deepEqual(bad, []);
  const links = read('i18n/ns/links.js');
  assert.match(links, /'links\.hintPhone'/, 'the text of the window of links has a phone form');
  assert.match(read('components/OpenLink.svelte') + read('views/Settings.svelte'), /links\.hintPhone/, 'and uses it');
});

// 3. the line of a chat in the list says what the link is, not the link
const labels = (c) => (c.kind === 'group' ? 'Invitation to a group' : c.kind === 'contact' ? 'Contact' + (c.name ? ' ' + c.name : '') : 'Link to join');
test('a link in the preview of a chat is named by what it is', () => {
  const data = Buffer.from(JSON.stringify({ g: 'g1' })).toString('base64url');
  assert.equal(labelCardLinks('echofog-group:3:' + data, labels), 'Invitation to a group');
  assert.equal(labelCardLinks('join us: echofog-group:2:' + data + ' please', labels), 'join us: Invitation to a group please');
  assert.equal(labelCardLinks('see https://example.com/a#b', labels), 'see https://example.com/a#b');
  assert.equal(labelCardLinks('hello', labels), 'hello');
  assert.match(chatsSource(), /labelCardLinks\(m\.text/, 'the preview of the list uses it');
});

// 4. a space has its calls in its voice rooms on both: the head offers no call button for a space, the phone included
test('the head of a space offers no call button on any platform; its voice rooms ring', () => {
  assert.match(read('features/chat/ChatHeader.svelte'), /\$: calls = !space;/);
});
