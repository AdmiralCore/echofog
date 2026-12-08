import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import boot from '../src/lib/i18n/ns/boot.js';
import links from '../src/lib/i18n/ns/links.js';
import { needsFirstLink } from '../src/lib/firstlink.js';

// FIRST-LINK-1: no built-in entry nodes (BOOT-RM-1), so a fresh profile is offered "paste a link or an invitation".

const offline = { peerCount: 0, state: 'offline' };
const online = { peerCount: 3, state: 'connected' };

test('a fresh profile (no chats, no peers) gets the paste-a-link step', () => {
  assert.equal(needsFirstLink([], offline, false), true);
});
test('the step goes away once there is a chat, a peer, or the user skipped it', () => {
  assert.equal(needsFirstLink([{ id: 'a' }], offline, false), false);
  assert.equal(needsFirstLink([], online, false), false);
  assert.equal(needsFirstLink([], offline, true), false);
});
test('a missing network status does not hide the step', () => {
  assert.equal(needsFirstLink([], null, false), true);
  assert.equal(needsFirstLink(null, undefined, false), true);
});

test('the offline banner no longer talks about built-in nodes and asks for a link', () => {
  assert.match(boot.ru['boot.offlineText'], /ссылк/i);
  assert.match(boot.ru['boot.offlineText'], /приглашени/i);
  assert.match(boot.en['boot.offlineText'], /link/i);
  assert.match(boot.en['boot.offlineText'], /invitation/i);
  for (const l of ['en', 'ru']) {
    assert.doesNotMatch(boot[l]['boot.offlineText'], /встроенн|built-in/i);
    assert.ok(boot[l]['boot.offlineOpen'], `${l} open button`);
    assert.ok(boot[l]['boot.offlineAction'], `${l} node button stays`);
  }
  assert.equal(boot.ru['boot.offlineOpen'], 'Открыть ссылку');
  assert.equal(boot.en['boot.offlineOpen'], 'Open a link');
});

test('the first-step texts exist in both languages', () => {
  for (const l of ['en', 'ru']) for (const k of ['first.title', 'first.text', 'first.placeholder', 'first.open', 'first.skip']) {
    assert.ok(links[l][`links.${k}`], `${l} links.${k}`);
  }
});

test('Shell banner opens the link dialog first; Chats shows the step through OpenLink only', () => {
  const shell = readFileSync(new URL('../src/lib/views/Shell.svelte', import.meta.url), 'utf8');
  assert.match(shell, /boot\.offlineOpen/);
  assert.match(shell, /openLinkDialog\(''\)/);
  const chats = readFileSync(new URL('../src/lib/views/Chats.svelte', import.meta.url), 'utf8');
  assert.match(chats, /needsFirstLink/);
  assert.match(chats, /openLinkDialog\(/);
  assert.match(chats, /links\.first\.title/);
});
